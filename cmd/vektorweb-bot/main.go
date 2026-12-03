package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"flag"
	"log"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"vektorweb/internal/identity"
)

type botWireMsg struct {
	Type         string    `json:"type"`
	ProtoVersion int       `json:"proto_version,omitempty"`
	Capabilities []string  `json:"capabilities,omitempty"`
	Nonce        string    `json:"nonce,omitempty"`
	Timestamp    int64     `json:"timestamp,omitempty"`
	PubKey       string    `json:"pubkey,omitempty"`
	TargetPub    string    `json:"target_pub,omitempty"`
	Signature    string    `json:"signature,omitempty"`
	AvatarHash   string    `json:"avatar_hash,omitempty"`
	Nick         string    `json:"nick,omitempty"`
	Pos          []float32 `json:"pos,omitempty"`
	Yaw          float32   `json:"yaw,omitempty"`
	Scale        float32   `json:"scale,omitempty"`
	AnimClip     int       `json:"anim_clip,omitempty"`
	Hash         string    `json:"hash,omitempty"`
	Seq          int       `json:"seq,omitempty"`
	Total        int       `json:"total,omitempty"`
	Data         string    `json:"data,omitempty"`
	Text         string    `json:"text,omitempty"`
	Channel      string    `json:"channel,omitempty"`
}

func isValidHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func askLlamaChat(endpoint, model, systemPrompt, prompt string, maxTokens int, temp float64) string {
	body, _ := json.Marshal(map[string]any{
		"model": model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": prompt},
		},
		"max_tokens":  maxTokens,
		"temperature": temp,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(endpoint, "/")+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		return ""
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.NewDecoder(resp.Body).Decode(&out) == nil && len(out.Choices) > 0 {
		return strings.TrimSpace(out.Choices[0].Message.Content)
	}
	return ""
}

func resolveBotAvatar(avatarArg string) (avatarHash string, avatarBytes []byte) {
	raw := strings.TrimSpace(avatarArg)
	if raw == "" || strings.EqualFold(raw, "none") {
		return "none", nil
	}
	if isValidHex64(raw) {
		return strings.ToLower(raw), nil
	}
	b, err := os.ReadFile(raw)
	if err != nil {
		log.Printf("Warning: could not read -avatar %q (%v); falling back to none", raw, err)
		return "none", nil
	}
	if len(b) < 20 || len(b) > 24*1024*1024 {
		log.Printf("Warning: -avatar %q size %d out of bounds; falling back to none", raw, len(b))
		return "none", nil
	}
	return identity.FileSHA256(b), b
}

func main() {
	relayURL := flag.String("relay", "ws://127.0.0.1:7777/", "Relay WebSocket URL (ws:// or wss://)")
	nick := flag.String("nick", "ambient_bot", "Bot display nickname")
	profile := flag.String("profile", "bot1", "State directory suffix under ~/.vektorweb-bot-<profile>")
	avatarArg := flag.String("avatar", "", "Path to local .glb avatar file, 64-char SHA-256 hash, or 'none'")
	scaleFlag := flag.Float64("scale", 1.0, "Avatar scale multiplier (0.25 to 4.0)")
	animClipFlag := flag.Int("anim", 0, "Animation clip index (-1 paused, 0+ clip index)")
	modeFlag := flag.String("mode", "orbit", "Movement mode: orbit | idle | pace")
	radius := flag.Float64("radius", 5.0, "Movement radius/distance in meters")
	speed := flag.Float64("speed", 0.45, "Movement speed multiplier")
	spawnX := flag.Float64("x", 0.0, "Anchor X coordinate")
	spawnY := flag.Float64("y", 1.65, "Anchor Y coordinate")
	spawnZ := flag.Float64("z", 0.0, "Anchor Z coordinate")
	greetMsg := flag.String("greet", "", "Optional greeting chat sent once shortly after joining")
	idleSay := flag.String("say", "", "Optional periodic ambient chat message")
	sayEverySec := flag.Int("say-every", 45, "Seconds between periodic -say messages (0 to disable)")
	replyChance := flag.Int("reply-chance", 65, "Percentage chance (0-100) to reply to incoming chat when -llm is set")
	llmURL := flag.String("llm", "", "Optional OpenAI-compatible /v1/chat/completions base URL (e.g. http://127.0.0.1:8080)")
	llmModel := flag.String("model", "local", "Model name passed to LLM endpoint")
	sysPrompt := flag.String("system", "You are a concise ambient peer in a 3D VektorWeb room. Reply in one short sentence.", "System prompt for LLM replies")
	maxTokens := flag.Int("max-tokens", 80, "Max tokens for LLM chat replies")
	temp := flag.Float64("temp", 0.7, "Sampling temperature for LLM chat replies")
	flag.Parse()

	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)
	u, err := url.Parse(*relayURL)
	if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") {
		log.Fatalf("invalid -relay URL %q", *relayURL)
	}

	home, _ := os.UserHomeDir()
	stateDir := filepath.Join(home, ".vektorweb-bot-"+*profile)
	_ = os.MkdirAll(stateDir, 0755)
	kp, err := identity.LoadOrCreate(stateDir)
	if err != nil {
		log.Fatalf("identity error: %v", err)
	}

	avHash, avBytes := resolveBotAvatar(*avatarArg)
	avScale := float32(*scaleFlag)
	if math.IsNaN(float64(avScale)) || math.IsInf(float64(avScale), 0) || avScale < 0.25 || avScale > 4.0 {
		avScale = 1.0
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		cancel()
	}()

	var writeMu sync.Mutex
	sendFrame := func(conn *websocket.Conn, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		writeMu.Lock()
		_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_ = conn.WriteMessage(websocket.TextMessage, b)
		writeMu.Unlock()
	}

	dialer := websocket.Dialer{
		HandshakeTimeout: 8 * time.Second,
		Subprotocols:     []string{"vektorweb.v1"},
	}
	conn, _, err := dialer.DialContext(ctx, *relayURL, nil)
	if err != nil {
		log.Fatalf("dial failed: %v", err)
	}
	defer conn.Close()

	var chal botWireMsg
	if err := conn.ReadJSON(&chal); err != nil || chal.Type != "CHALLENGE" {
		log.Fatalf("challenge failed: %v", err)
	}
	sig := kp.SignChallenge(chal.Nonce, chal.Timestamp, u.Hostname())
	authMsg := botWireMsg{
		Type:         "AUTH",
		ProtoVersion: 1,
		Capabilities: []string{"3d_glb", "props"},
		Nonce:        chal.Nonce,
		Timestamp:    chal.Timestamp,
		PubKey:       kp.PubHex(),
		Nick:         *nick,
		Signature:    sig,
		AvatarHash:   avHash,
	}
	if err := conn.WriteJSON(authMsg); err != nil {
		log.Fatalf("auth write failed: %v", err)
	}

	log.Printf("Bot %s (%s...) connected to %s [avatar=%s scale=%.2f mode=%s]",
		*nick, kp.PubHex()[:12], *relayURL, avHash[:minIntBot(12, len(avHash))], avScale, *modeFlag)

	if strings.TrimSpace(*greetMsg) != "" {
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(600 * time.Millisecond):
				sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: strings.TrimSpace(*greetMsg)})
			}
		}()
	}

	if strings.TrimSpace(*idleSay) != "" && *sayEverySec > 0 {
		go func() {
			ticker := time.NewTicker(time.Duration(*sayEverySec) * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: strings.TrimSpace(*idleSay)})
				}
			}
		}()
	}

	// Movement & state broadcast loop (~20 Hz)
	go func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		t0 := time.Now()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				elapsed := time.Since(t0).Seconds() * (*speed)
				x := float32(*spawnX)
				y := float32(*spawnY)
				z := float32(*spawnZ)
				yaw := float32(0)

				switch strings.ToLower(strings.TrimSpace(*modeFlag)) {
				case "idle":
					// Stay anchored at (x, y, z)
				case "pace":
					offset := float32(math.Sin(elapsed)) * float32(*radius)
					x += offset
					if math.Cos(elapsed) >= 0 {
						yaw = 90
					} else {
						yaw = -90
					}
				default: // "orbit"
					x += float32(math.Cos(elapsed)) * float32(*radius)
					z += float32(math.Sin(elapsed)) * float32(*radius)
					yaw = float32(math.Atan2(float64(-math.Sin(elapsed)), float64(math.Cos(elapsed))) * 180.0 / math.Pi)
				}

				sendFrame(conn, botWireMsg{
					Type:       "STATE",
					Nick:       *nick,
					Pos:        []float32{x, y, z},
					Yaw:        yaw,
					Scale:      avScale,
					AnimClip:   *animClipFlag,
					AvatarHash: avHash,
				})
			}
		}
	}()

	// Serve custom .glb avatar chunks on REQ_ASSET when a local file was provided
	streamAvatarTo := func(requesterPub string) {
		if len(avBytes) == 0 || avHash == "none" {
			return
		}
		go func(target string) {
			const chunkSize = 48 * 1024
			total := (len(avBytes) + chunkSize - 1) / chunkSize
			for i := 0; i < total; i++ {
				start := i * chunkSize
				end := start + chunkSize
				if end > len(avBytes) {
					end = len(avBytes)
				}
				sendFrame(conn, botWireMsg{
					Type:      "ASSET_CHUNK",
					TargetPub: target,
					Hash:      avHash,
					Seq:       i,
					Total:     total,
					Data:      base64.StdEncoding.EncodeToString(avBytes[start:end]),
				})
				time.Sleep(10 * time.Millisecond)
			}
		}(requesterPub)
	}

	lastReply := time.Now().Add(-30 * time.Second)
	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var m botWireMsg
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.Type == "REQ_ASSET" && strings.EqualFold(m.Hash, avHash) && isValidHex64(m.PubKey) &&
			(m.TargetPub == "" || strings.EqualFold(m.TargetPub, kp.PubHex())) {
			streamAvatarTo(m.PubKey)
			continue
		}
		if m.Type == "CHAT" && m.PubKey != "" && m.PubKey != kp.PubHex() {
			if strings.TrimSpace(*llmURL) != "" && time.Since(lastReply) > 8*time.Second {
				chance := *replyChance
				if chance < 0 {
					chance = 0
				} else if chance > 100 {
					chance = 100
				}
				if rand.Intn(100) < chance {
					lastReply = time.Now()
					go func(incoming string) {
						ans := askLlamaChat(*llmURL, *llmModel, *sysPrompt, incoming, *maxTokens, *temp)
						if ans == "" {
							return
						}
						if len(ans) > 220 {
							ans = ans[:220]
						}
						sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: ans})
					}(m.Text)
				}
			}
		}
	}
}

func minIntBot(a, b int) int {
	if a < b {
		return a
	}
	return b
}
