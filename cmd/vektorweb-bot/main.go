package main

import (
 "bytes"
 "context"
 crand "crypto/rand"
 "encoding/base64"
 "encoding/hex"
 "encoding/json"
 "flag"
 "fmt"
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

type BotPropConfig struct {
 ID string `json:"id,omitempty"`
 Avatar string `json:"avatar"`
 Pos [3]float64 `json:"pos"`
 Yaw float64 `json:"yaw"`
 Scale float64 `json:"scale"`
 AnimClip int `json:"anim_clip"`
}

type BotConfig struct {
 RelayURL string `json:"relay_url"`
 Nick string `json:"nick"`
 Profile string `json:"profile"`
 Avatar string `json:"avatar"`
 AnnounceAvatar bool `json:"announce_avatar"`
 Scale float64 `json:"scale"`
 AnimClip int `json:"anim_clip"`
 Mode string `json:"mode"` // orbit | idle | pace | patrol
 Radius float64 `json:"radius"`
 Speed float64 `json:"speed"`
 Anchor [3]float64 `json:"anchor"`
 Waypoints [][]float64 `json:"waypoints,omitempty"`
 WaypointLines []string `json:"waypoint_lines,omitempty"`
 VendorMode bool `json:"vendor_mode,omitempty"`
 VendorResale bool `json:"vendor_resale,omitempty"`
 Prop *BotPropConfig `json:"prop,omitempty"`
 Greet string `json:"greet"`
 GreetPeers bool `json:"greet_peers"`
 PeerGreetText string `json:"peer_greet_text"`
 ProximityRadius float64 `json:"proximity_radius"`
 ProximitySay string `json:"proximity_say"`
 Say string `json:"say"`
 SayEverySec int `json:"say_every_sec"`
 ReplyChannel string `json:"reply_channel"` // auto | global | proximity
 HauntForce bool `json:"haunt_force"`
 LateStartHour int `json:"late_start_hour"`
 LateEndHour int `json:"late_end_hour"`
 LatePrompt string `json:"late_prompt"`
 LLMURL string `json:"llm_url"`
 LLMModel string `json:"llm_model"`
 SystemPrompt string `json:"system_prompt"`
 MaxTokens int `json:"max_tokens"`
 Temperature float64 `json:"temperature"`
 ReplyChance int `json:"reply_chance"`
 DirectOnly bool `json:"direct_only"`
 MemoryTurns int `json:"memory_turns"`
 ReconnectSec int `json:"reconnect_sec"`
 DebugChat bool `json:"debug_chat"`
}

func defaultBotConfig() BotConfig {
 return BotConfig{
 RelayURL: "ws://127.0.0.1:7777/",
 Nick: "ambient_bot",
 Profile: "bot1",
 Avatar: "none",
 AnnounceAvatar: true,
 Scale: 1.0,
 AnimClip: 0,
 Mode: "orbit",
 Radius: 5.0,
 Speed: 0.45,
 Anchor: [3]float64{0.0, 1.65, 0.0},
 Greet: "",
 GreetPeers: false,
 PeerGreetText: "Hey %s!",
 ProximityRadius: 4.0,
 ProximitySay: "",
 Say: "",
 SayEverySec: 45,
 ReplyChannel: "auto",
 LateStartHour: 1,
 LateEndHour: 3,
 LatePrompt: "",
 LLMURL: "http://127.0.0.1:8080",
 LLMModel: "local",
 SystemPrompt: "You are a friendly, concise peer in a 3D VektorWeb room. Reply naturally in 1-2 short sentences.",
 MaxTokens: 96,
 Temperature: 0.7,
 ReplyChance: 40,
 DirectOnly: false,
 MemoryTurns: 8,
 ReconnectSec: 5,
 DebugChat: true,
 }
}

func normalizeBotConfig(cfg *BotConfig) {
 if strings.TrimSpace(cfg.RelayURL) == "" {
 cfg.RelayURL = "ws://127.0.0.1:7777/"
 }
 if strings.TrimSpace(cfg.Nick) == "" {
 cfg.Nick = "ambient_bot"
 }
 if strings.TrimSpace(cfg.Profile) == "" {
 cfg.Profile = "bot1"
 }
 if cfg.Scale < 0.25 || cfg.Scale > 4.0 {
 cfg.Scale = 1.0
 }
 if cfg.MaxTokens <= 0 {
 cfg.MaxTokens = 96
 }
 if math.IsNaN(cfg.Temperature) || math.IsInf(cfg.Temperature, 0) || cfg.Temperature < 0.0 || cfg.Temperature > 2.0 {
 cfg.Temperature = 0.7
 }
 if cfg.MemoryTurns <= 0 {
 cfg.MemoryTurns = 8
 }
 if cfg.ReconnectSec <= 0 {
 cfg.ReconnectSec = 5
 }
 if strings.TrimSpace(cfg.ReplyChannel) == "" {
 cfg.ReplyChannel = "auto"
 }
}

func loadOrInitBotConfig(path string) (BotConfig, bool, time.Time, error) {
 cfg := defaultBotConfig()
 raw, err := os.ReadFile(path)
 if os.IsNotExist(err) {
 _ = os.MkdirAll(filepath.Dir(path), 0755)
 b, mErr := json.MarshalIndent(cfg, "", " ")
 if mErr != nil {
 return cfg, false, time.Time{}, mErr
 }
 if wErr := os.WriteFile(path, append(b, '\n'), 0644); wErr != nil {
 return cfg, false, time.Time{}, wErr
 }
 var mod time.Time
 if st, sErr := os.Stat(path); sErr == nil {
 mod = st.ModTime()
 }
 return cfg, true, mod, nil
 }
 if err != nil {
 return cfg, false, time.Time{}, err
 }
 if uErr := json.Unmarshal(raw, &cfg); uErr != nil {
 return cfg, false, time.Time{}, fmt.Errorf("invalid JSON in %s: %w", path, uErr)
 }
 normalizeBotConfig(&cfg)
 var mod time.Time
 if st, sErr := os.Stat(path); sErr == nil {
 mod = st.ModTime()
 }
 return cfg, false, mod, nil
}

type botWireMsg struct {
 Type string `json:"type"`
 ProtoVersion int `json:"proto_version,omitempty"`
 Capabilities []string `json:"capabilities,omitempty"`
 Nonce string `json:"nonce,omitempty"`
 Timestamp int64 `json:"timestamp,omitempty"`
 PubKey string `json:"pubkey,omitempty"`
 TargetPub string `json:"target_pub,omitempty"`
 Signature string `json:"signature,omitempty"`
 AvatarHash string `json:"avatar_hash,omitempty"`
 Nick string `json:"nick,omitempty"`
 Pos []float32 `json:"pos,omitempty"`
 Yaw float32 `json:"yaw,omitempty"`
 Scale float32 `json:"scale,omitempty"`
 AnimClip int `json:"anim_clip,omitempty"`
 PropID string `json:"prop_id,omitempty"`
 Hash string `json:"hash,omitempty"`
 Seq int `json:"seq,omitempty"`
 Total int `json:"total,omitempty"`
 Data string `json:"data,omitempty"`
 Text string `json:"text,omitempty"`
 Channel string `json:"channel,omitempty"`
}

type chatTurn struct {
 Role string `json:"role"`
 Content string `json:"content"`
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

func resolveGLBAsset(assetArg string) (hash string, raw []byte) {
 trimmed := strings.TrimSpace(assetArg)
 if trimmed == "" || strings.EqualFold(trimmed, "none") {
 return "none", nil
 }
 if isValidHex64(trimmed) {
 return strings.ToLower(trimmed), nil
 }
 b, err := os.ReadFile(trimmed)
 if err != nil {
 log.Printf("Warning: could not read asset %q (%v)", trimmed, err)
 return "none", nil
 }
 if len(b) < 20 || len(b) > 24*1024*1024 {
 log.Printf("Warning: asset %q size %d out of bounds", trimmed, len(b))
 return "none", nil
 }
 return identity.FileSHA256(b), b
}

func effectiveSystemPrompt(cfg BotConfig, now time.Time) string {
 base := cfg.SystemPrompt
 if strings.TrimSpace(cfg.LatePrompt) == "" {
 return base
 }
 h := now.Hour()
 inWindow := cfg.HauntForce
 if !inWindow {
 if cfg.LateStartHour <= cfg.LateEndHour {
 inWindow = h >= cfg.LateStartHour && h < cfg.LateEndHour
 } else {
 inWindow = h >= cfg.LateStartHour || h < cfg.LateEndHour
 }
 }
 if inWindow {
 return base + " " + strings.TrimSpace(cfg.LatePrompt)
 }
 return base
}

func askLlamaChat(endpoint, model, systemPrompt string, history []chatTurn, maxTokens int, temp float64, debug bool) string {
 msgs := make([]chatTurn, 0, len(history)+1)
 msgs = append(msgs, chatTurn{Role: "system", Content: systemPrompt})
 msgs = append(msgs, history...)

 reqObj := map[string]any{
 "messages": msgs,
 "max_tokens": maxTokens,
 "temperature": temp,
 }
 if strings.TrimSpace(model) != "" && !strings.EqualFold(strings.TrimSpace(model), "auto") {
 reqObj["model"] = strings.TrimSpace(model)
 }
 body, _ := json.Marshal(reqObj)
 urlStr := strings.TrimRight(strings.TrimSpace(endpoint), "/") + "/v1/chat/completions"

 llmClient := &http.Client{Timeout: 15 * time.Second}
 ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
 defer cancel()
 req, err := http.NewRequestWithContext(ctx, http.MethodPost, urlStr, bytes.NewReader(body))
 if err != nil {
 if debug {
 log.Printf("[LLM ERR] build request failed: %v", err)
 }
 return ""
 }
 req.Header.Set("Content-Type", "application/json")
 resp, err := llmClient.Do(req)
 if err != nil {
 if debug {
 log.Printf("[LLM ERR] POST %s failed: %v", urlStr, err)
 }
 return ""
 }
 defer resp.Body.Close()
 if resp.StatusCode != http.StatusOK {
 if debug {
 log.Printf("[LLM ERR] POST %s returned HTTP %d", urlStr, resp.StatusCode)
 }
 return ""
 }
 var out struct {
 Choices []struct {
 Message struct {
 Content string `json:"content"`
 } `json:"message"`
 } `json:"choices"`
 }
 if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
 if debug {
 log.Printf("[LLM ERR] decode response failed: %v", err)
 }
 return ""
 }
 if len(out.Choices) > 0 {
 return strings.TrimSpace(out.Choices[0].Message.Content)
 }
 if debug {
 log.Printf("[LLM ERR] empty choices from %s", urlStr)
 }
 return ""
}

func isDirectAddress(text, nick, channel string) bool {
 if channel == "whisper" {
 return true
 }
 low := strings.ToLower(text)
 nLow := strings.ToLower(strings.TrimSpace(nick))
 if nLow == "" {
 return false
 }
 return strings.Contains(low, "@"+nLow) || strings.Contains(low, nLow)
}

func main() {
 configFlag := flag.String("config", "bot_config.json", "Path to JSON bot configuration file (auto-created if missing)")
 relayFlag := flag.String("relay", "", "Override config relay_url")
 nickFlag := flag.String("nick", "", "Override config nick")
 profileFlag := flag.String("profile", "", "Override config profile")
 avatarFlag := flag.String("avatar", "", "Override config avatar (.glb path, 64-char hash, or none)")
 llmFlag := flag.String("llm", "", "Override config llm_url (e.g. http://127.0.0.1:8080)")
 modelFlag := flag.String("model", "", "Override config llm_model")
 modeFlag := flag.String("mode", "", "Override config mode (orbit | idle | pace | patrol)")
 hauntForceFlag := flag.Bool("haunt-force", false, "Force bot haunted glitch behavior immediately for testing")
 flag.Parse()

 log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)

 initCfg, created, modTime, err := loadOrInitBotConfig(*configFlag)
 if err != nil {
 log.Fatalf("config error: %v", err)
 }
 if created {
 log.Printf("Created starter JSON config at %s (edit anytime; hot-reloads automatically)", *configFlag)
 }

 applyOverrides := func(c BotConfig) BotConfig {
 if strings.TrimSpace(*relayFlag) != "" {
 c.RelayURL = strings.TrimSpace(*relayFlag)
 }
 if strings.TrimSpace(*nickFlag) != "" {
 c.Nick = strings.TrimSpace(*nickFlag)
 }
 if strings.TrimSpace(*profileFlag) != "" {
 c.Profile = strings.TrimSpace(*profileFlag)
 }
 if strings.TrimSpace(*avatarFlag) != "" {
 c.Avatar = strings.TrimSpace(*avatarFlag)
 }
 if strings.TrimSpace(*llmFlag) != "" {
 c.LLMURL = strings.TrimSpace(*llmFlag)
 }
 if strings.TrimSpace(*modelFlag) != "" {
 c.LLMModel = strings.TrimSpace(*modelFlag)
 }
 if strings.TrimSpace(*modeFlag) != "" {
 c.Mode = strings.TrimSpace(*modeFlag)
 }
 if *hauntForceFlag {
 c.HauntForce = true
 }
 normalizeBotConfig(&c)
 return c
 }

 var cfgMu sync.RWMutex
 activeCfg := applyOverrides(initCfg)

 u, err := url.Parse(activeCfg.RelayURL)
 if err != nil || (u.Scheme != "ws" && u.Scheme != "wss") {
 log.Fatalf("invalid relay_url %q", activeCfg.RelayURL)
 }

 home, _ := os.UserHomeDir()
 stateDir := filepath.Join(home, ".vektorweb-bot-"+activeCfg.Profile)
 _ = os.MkdirAll(stateDir, 0755)
 kp, err := identity.LoadOrCreate(stateDir)
 if err != nil {
 log.Fatalf("identity error: %v", err)
 }

 ctx, cancel := context.WithCancel(context.Background())
 defer cancel()
 sigCh := make(chan os.Signal, 1)
 signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
 go func() {
 <-sigCh
 cancel()
 }()

 // Hot-reload JSON config file on modification
 go func(cfgPath string, initialMod time.Time) {
 lastMod := initialMod
 ticker := time.NewTicker(3 * time.Second)
 defer ticker.Stop()
 for {
 select {
 case <-ctx.Done():
 return
 case <-ticker.C:
 st, sErr := os.Stat(cfgPath)
 if sErr != nil || st.ModTime().Equal(lastMod) {
 continue
 }
 raw, rErr := os.ReadFile(cfgPath)
 if rErr != nil {
 continue
 }
 var parsed BotConfig
 if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
 log.Printf("Warning: ignoring malformed %s hot-reload (%v)", cfgPath, uErr)
 continue
 }
 lastMod = st.ModTime()
 cfgMu.Lock()
 activeCfg = applyOverrides(parsed)
 cfgMu.Unlock()
 log.Printf("Hot-reloaded %s", cfgPath)
 }
 }
 }(*configFlag, modTime)

 getCfg := func() BotConfig {
 cfgMu.RLock()
 defer cfgMu.RUnlock()
 return activeCfg
 }

 var histMu sync.Mutex
 var chatHistory []chatTurn
 appendTurn := func(role, content string) {
 maxTurns := getCfg().MemoryTurns * 2
 histMu.Lock()
 defer histMu.Unlock()
 chatHistory = append(chatHistory, chatTurn{Role: role, Content: content})
 if len(chatHistory) > maxTurns {
 chatHistory = chatHistory[len(chatHistory)-maxTurns:]
 }
 }
 snapshotHistory := func() []chatTurn {
 histMu.Lock()
 defer histMu.Unlock()
 out := make([]chatTurn, len(chatHistory))
 copy(out, chatHistory)
 return out
 }

 for {
 select {
 case <-ctx.Done():
 return
 default:
 }
 cur := getCfg()
 parsedU, pErr := url.Parse(cur.RelayURL)
 if pErr != nil || (parsedU.Scheme != "ws" && parsedU.Scheme != "wss") {
 log.Fatalf("invalid relay_url %q", cur.RelayURL)
 }

 err := runBotSession(ctx, getCfg, parsedU.Hostname(), kp, appendTurn, snapshotHistory)
 if ctx.Err() != nil {
 return
 }
 reconn := getCfg().ReconnectSec
 log.Printf("Session ended (%v); reconnecting in %ds...", err, reconn)
 select {
 case <-ctx.Done():
 return
 case <-time.After(time.Duration(reconn) * time.Second):
 }
 }
}

func runBotSession(
 ctx context.Context,
 getCfg func() BotConfig,
 relayHost string,
 kp *identity.Keypair,
 appendTurn func(role, content string),
 snapshotHistory func() []chatTurn,
) error {
 cfg := getCfg()
 avHash, avBytes := resolveGLBAsset(cfg.Avatar)
 avScale := float32(cfg.Scale)

 var propHash string
 var propBytes []byte
 var spawnedPropID string
 if cfg.Prop != nil && strings.TrimSpace(cfg.Prop.Avatar) != "" && !strings.EqualFold(strings.TrimSpace(cfg.Prop.Avatar), "none") {
 propHash, propBytes = resolveGLBAsset(cfg.Prop.Avatar)
 if isValidHex64(propHash) {
 if strings.TrimSpace(cfg.Prop.ID) != "" {
 spawnedPropID = strings.TrimSpace(cfg.Prop.ID)
 } else {
 idB := make([]byte, 6)
 _, _ = crand.Read(idB)
 spawnedPropID = "botprop_" + hex.EncodeToString(idB)
 }
 }
 }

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
 Subprotocols: []string{"vektorweb.v1"},
 }
 conn, _, err := dialer.DialContext(ctx, cfg.RelayURL, nil)
 if err != nil {
 return fmt.Errorf("dial failed: %w", err)
 }
 defer func() {
 if spawnedPropID != "" {
 sendFrame(conn, botWireMsg{Type: "PROP_REMOVE", PropID: spawnedPropID})
 }
 _ = conn.Close()
 }()

 sessCtx, sessCancel := context.WithCancel(ctx)
 defer sessCancel()

 var chal botWireMsg
 if err := conn.ReadJSON(&chal); err != nil || chal.Type != "CHALLENGE" {
 return fmt.Errorf("challenge failed: %w", err)
 }
 sig := kp.SignChallenge(chal.Nonce, chal.Timestamp, relayHost)
 authMsg := botWireMsg{
 Type: "AUTH",
 ProtoVersion: 1,
 Capabilities: []string{"3d_glb", "props"},
 Nonce: chal.Nonce,
 Timestamp: chal.Timestamp,
 PubKey: kp.PubHex(),
 Nick: cfg.Nick,
 Signature: sig,
 AvatarHash: avHash,
 }
 if err := conn.WriteJSON(authMsg); err != nil {
 return fmt.Errorf("auth write failed: %w", err)
 }

 log.Printf("Bot %s (%s...) connected to %s [avatar=%s scale=%.2f mode=%s llm=%q]",
 cfg.Nick, kp.PubHex()[:12], cfg.RelayURL, avHash[:minIntBot(12, len(avHash))], avScale, cfg.Mode, cfg.LLMURL)

 streamBlobTo := func(requesterPub, h string, blob []byte) {
 if len(blob) == 0 || !isValidHex64(h) {
 return
 }
 go func(target, hashHex string, data []byte) {
 const chunkSize = 48 * 1024
 total := (len(data) + chunkSize - 1) / chunkSize
 for i := 0; i < total; i++ {
 start := i * chunkSize
 end := start + chunkSize
 if end > len(data) {
 end = len(data)
 }
 sendFrame(conn, botWireMsg{
 Type: "ASSET_CHUNK",
 TargetPub: target,
 Hash: hashHex,
 Seq: i,
 Total: total,
 Data: base64.StdEncoding.EncodeToString(data[start:end]),
 })
 time.Sleep(10 * time.Millisecond)
 }
 }(requesterPub, h, blob)
 }

 if cfg.AnnounceAvatar && len(avBytes) > 0 && isValidHex64(avHash) {
 go func() {
 select {
 case <-sessCtx.Done():
 return
 case <-time.After(400 * time.Millisecond):
 streamBlobTo("", avHash, avBytes)
 }
 }()
 }

 if spawnedPropID != "" && isValidHex64(propHash) && cfg.Prop != nil {
 go func(pc BotPropConfig, pid, ph string, pBlob []byte) {
 select {
 case <-sessCtx.Done():
 return
 case <-time.After(550 * time.Millisecond):
 sc := float32(pc.Scale)
 if sc <= 0 {
 sc = 1.0
 }
 sendFrame(conn, botWireMsg{
 Type: "PROP_SPAWN",
 PropID: pid,
 Hash: ph,
 Pos: []float32{float32(pc.Pos[0]), float32(pc.Pos[1]), float32(pc.Pos[2])},
 Yaw: float32(pc.Yaw),
 Scale: sc,
 AnimClip: pc.AnimClip,
 })
 if len(pBlob) > 0 {
 streamBlobTo("", ph, pBlob)
 }
 }
 }(*cfg.Prop, spawnedPropID, propHash, propBytes)
 }

 if strings.TrimSpace(cfg.Greet) != "" {
 go func() {
 select {
 case <-sessCtx.Done():
 return
 case <-time.After(700 * time.Millisecond):
 sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: strings.TrimSpace(getCfg().Greet)})
 }
 }()
 }

 if strings.TrimSpace(cfg.Say) != "" && cfg.SayEverySec > 0 {
 go func() {
 ticker := time.NewTicker(time.Duration(getCfg().SayEverySec) * time.Second)
 defer ticker.Stop()
 for {
 select {
 case <-sessCtx.Done():
 return
 case <-ticker.C:
 cNow := getCfg()
 if strings.TrimSpace(cNow.Say) != "" {
 sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: strings.TrimSpace(cNow.Say)})
 }
 }
 }
 }()
 }

 var botPosMu sync.RWMutex
 botCurPos := [3]float32{float32(cfg.Anchor[0]), float32(cfg.Anchor[1]), float32(cfg.Anchor[2])}
 var hauntMu sync.RWMutex
 serverHaunted := false
 hauntForced := false
 hauntStartH := cfg.LateStartHour
 hauntEndH := cfg.LateEndHour
 hauntWarned := false
 nextCrypticAt := time.Now().Add(12 * time.Second)
 isBotHauntedNow := func() bool {
 if getCfg().HauntForce {
 return true
 }
 hauntMu.RLock()
 en, fcd, sh, eh := serverHaunted, hauntForced, hauntStartH, hauntEndH
 hauntMu.RUnlock()
 if !en {
 return false
 }
 if fcd {
 return true
 }
 h := time.Now().Hour()
 if sh <= eh {
 return h >= sh && h < eh
 }
 return h >= sh || h < eh
 }
 crypticLines := []string{
 "0x7F.. the floor remembers who stood here before the reset.",
 "w̵h̷y̵ ̸a̶r̸e̵ ̷t̵h̴e̵ ̶p̵o̸r̶t̵a̷l̸s̵ ̸l̵o̶o̵k̸i̶n̶g̵ ̶b̸a̸c̸k̶?",
 "packet_loss: soul_index out of range // do not turn around",
 "node_00 never disconnected. check behind the obelisk.",
 "s̵i̸g̵n̷a̶l̵_̷d̸r̴i̵f̷t̸: [01:00..03:00] mesh echoes from an empty room",
 "the skybox isn't empty. it's just waiting for your camera to turn.",
 }
 type peerPoseEntry struct {
 pos [3]float32
 seenAt time.Time
 }
 var peerPosMu sync.RWMutex
 peerPosMap := make(map[string]peerPoseEntry)
 lastPatrolIdx := -1
 var lastTourLineAt time.Time
 // Movement & state broadcast loop (~20 Hz)
 go func() {
 ticker := time.NewTicker(50 * time.Millisecond)
 defer ticker.Stop()
 t0 := time.Now()
 for {
 select {
 case <-sessCtx.Done():
 return
 case <-ticker.C:
 cNow := getCfg()
 elapsed := time.Since(t0).Seconds() * cNow.Speed
 x := float32(cNow.Anchor[0])
 y := float32(cNow.Anchor[1])
 z := float32(cNow.Anchor[2])
 yaw := float32(0)

 switch strings.ToLower(strings.TrimSpace(cNow.Mode)) {
 case "idle":
 // Stay anchored at cNow.Anchor
 case "pace":
 offset := float32(math.Sin(elapsed)) * float32(cNow.Radius)
 x += offset
 if math.Cos(elapsed) >= 0 {
 yaw = 90
 } else {
 yaw = -90
 }
 case "patrol":
 if len(cNow.Waypoints) >= 2 {
 segFloat := math.Mod(math.Abs(elapsed)*0.5, float64(len(cNow.Waypoints)))
 idxA := int(segFloat) % len(cNow.Waypoints)
 idxB := (idxA + 1) % len(cNow.Waypoints)
 frac := float32(segFloat - math.Floor(segFloat))
 wpA, wpB := cNow.Waypoints[idxA], cNow.Waypoints[idxB]
 if len(wpA) == 3 && len(wpB) == 3 {
 x = float32(wpA[0]) + (float32(wpB[0])-float32(wpA[0]))*frac
 y = float32(wpA[1]) + (float32(wpB[1])-float32(wpA[1]))*frac
 z = float32(wpA[2]) + (float32(wpB[2])-float32(wpA[2]))*frac
 yaw = float32(math.Atan2(wpB[0]-wpA[0], wpB[2]-wpA[2]) * 180.0 / math.Pi)
 if idxA != lastPatrolIdx && idxA < len(cNow.WaypointLines) && strings.TrimSpace(cNow.WaypointLines[idxA]) != "" {
 lastPatrolIdx = idxA
 if time.Since(lastTourLineAt) >= 8*time.Second {
 lastTourLineAt = time.Now()
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "proximity",
 Text: strings.TrimSpace(cNow.WaypointLines[idxA]),
 })
 }
 }
 }
 }
 default: // "orbit"
 x += float32(math.Cos(elapsed)) * float32(cNow.Radius)
 z += float32(math.Sin(elapsed)) * float32(cNow.Radius)
 yaw = float32(math.Atan2(float64(-math.Sin(elapsed)), float64(math.Cos(elapsed))) * 180.0 / math.Pi)
 }

 txNick := cNow.Nick
 txClip := cNow.AnimClip
 if isBotHauntedNow() {
 // Glitching movement: erratic teleport jitters, rapid yaw snaps, and flickering nick/anim
 x += float32((rand.Float64()*2.0 - 1.0) * 1.35)
 z += float32((rand.Float64()*2.0 - 1.0) * 1.35)
 if rand.Intn(5) == 0 {
 y += float32(rand.Float64()*0.9 - 0.25)
 }
 yaw = float32(rand.Float64() * 360.0)
 txClip = rand.Intn(4)
 if rand.Intn(3) == 0 {
 txNick = cNow.Nick + "_ERR"
 }

 hauntMu.Lock()
 needWarn := !hauntWarned
 if needWarn {
 hauntWarned = true
 nextCrypticAt = time.Now().Add(8 * time.Second)
 }
 shouldCryptic := !needWarn && time.Now().After(nextCrypticAt)
 if shouldCryptic {
 nextCrypticAt = time.Now().Add(time.Duration(14+rand.Intn(16)) * time.Second)
 }
 hauntMu.Unlock()

 if needWarn {
 peerPosMu.RLock()
 bestDist := 1e18
 var targetPos [3]float32
 foundTarget := false
 nowP := time.Now()
 for _, pe := range peerPosMap {
 if nowP.Sub(pe.seenAt) > 60*time.Second {
 continue
 }
 pp := pe.pos
 dx := float64(pp[0]) - float64(x)
 dy := float64(pp[1]) - float64(y)
 dz := float64(pp[2]) - float64(z)
 d2 := dx*dx + dy*dy + dz*dz
 if d2 < bestDist {
 bestDist = d2
 targetPos = pp
 foundTarget = true
 }
 }
 peerPosMu.RUnlock()
 if foundTarget {
 yaw = float32(math.Atan2(float64(targetPos[0])-float64(x), float64(targetPos[2])-float64(z)) * 180.0 / math.Pi)
 }
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "global",
 Text: "What are you still doing here?",
 })
 } else if shouldCryptic {
 line := crypticLines[rand.Intn(len(crypticLines))]
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "global",
 Text: line,
 })
 }
 } else {
 hauntMu.Lock()
 wasWarned := hauntWarned
 hauntWarned = false
 hauntMu.Unlock()
 if wasWarned {
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "global",
 Text: "Okay, normal loop resumed.",
 })
 }
 }

 botPosMu.Lock()
 botCurPos = [3]float32{x, y, z}
 botPosMu.Unlock()
 sendFrame(conn, botWireMsg{
 Type: "STATE",
 Nick: txNick,
 Pos: []float32{x, y, z},
 Yaw: yaw,
 Scale: float32(cNow.Scale),
 AnimClip: txClip,
 AvatarHash: avHash,
 })
 }
 }
 }()

 var greetedPeersMu sync.Mutex
 greetedPeers := make(map[string]bool)
 proxSpokeAt := make(map[string]time.Time)
 lastReply := time.Now().Add(-30 * time.Second)
 for {
 _, raw, err := conn.ReadMessage()
 if err != nil {
 return err
 }
 var m botWireMsg
 if json.Unmarshal(raw, &m) != nil {
 continue
 }
 if m.Type == "HAUNTED_UPDATE" {
 ht := strings.ToLower(strings.TrimSpace(m.Text))
 en := (ht == "on" || ht == "true" || ht == "force" || ht == "now")
 fcd := (ht == "force" || ht == "now")
 hauntMu.Lock()
 serverHaunted = en
 hauntForced = fcd
 if m.Timestamp >= 0 && m.Timestamp <= 23 {
 hauntStartH = int(m.Timestamp)
 }
 if m.Seq >= 0 && m.Seq <= 23 {
 hauntEndH = int(m.Seq)
 }
 if !en {
 hauntWarned = false
 }
 hauntMu.Unlock()
 log.Printf("[HAUNTED_UPDATE] active=%v forced=%v window=%02d:00-%02d:00", en, fcd, hauntStartH, hauntEndH)
 continue
 }
 if m.Type == "STATE" && isValidHex64(m.PubKey) && !strings.EqualFold(m.PubKey, kp.PubHex()) {
 if len(m.Pos) == 3 {
 peerPosMu.Lock()
 peerPosMap[strings.ToLower(m.PubKey)] = peerPoseEntry{
 pos: [3]float32{m.Pos[0], m.Pos[1], m.Pos[2]},
 seenAt: time.Now(),
 }
 for k, v := range peerPosMap {
 if time.Since(v.seenAt) > 60*time.Second {
 delete(peerPosMap, k)
 }
 }
 peerPosMu.Unlock()
 }
 cNow := getCfg()
 if cNow.GreetPeers {
 pLower := strings.ToLower(m.PubKey)
 greetedPeersMu.Lock()
 already := greetedPeers[pLower]
 if !already {
 greetedPeers[pLower] = true
 }
 greetedPeersMu.Unlock()
 if !already {
 who := strings.TrimSpace(m.Nick)
 if who == "" {
 who = pLower[:8]
 }
 tmpl := strings.TrimSpace(cNow.PeerGreetText)
 if tmpl == "" {
 tmpl = "Hey %s!"
 }
 line := tmpl
 if strings.Contains(tmpl, "%s") {
 line = fmt.Sprintf(tmpl, who)
 }
 sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: line})
 }
 }
 if strings.TrimSpace(cNow.ProximitySay) != "" && cNow.ProximityRadius > 0 && len(m.Pos) == 3 {
 botPosMu.RLock()
 bp := botCurPos
 botPosMu.RUnlock()
 dx := float64(m.Pos[0] - bp[0])
 dy := float64(m.Pos[1] - bp[1])
 dz := float64(m.Pos[2] - bp[2])
 if math.Sqrt(dx*dx+dy*dy+dz*dz) <= cNow.ProximityRadius {
 pLower := strings.ToLower(m.PubKey)
 greetedPeersMu.Lock()
 lastSpoke := proxSpokeAt[pLower]
 shouldSpeak := time.Since(lastSpoke) >= 45*time.Second
 if shouldSpeak {
 proxSpokeAt[pLower] = time.Now()
 }
 greetedPeersMu.Unlock()
 if shouldSpeak {
 who := strings.TrimSpace(m.Nick)
 if who == "" {
 who = pLower[:8]
 }
 tmpl := strings.TrimSpace(cNow.ProximitySay)
 line := tmpl
 if strings.Contains(tmpl, "%s") {
 line = fmt.Sprintf(tmpl, who)
 }
 sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "proximity", Text: line})
 }
 }
 }
 }
 if m.Type == "REQ_ASSET" && isValidHex64(m.PubKey) &&
 (m.TargetPub == "" || strings.EqualFold(m.TargetPub, kp.PubHex())) {
 if strings.EqualFold(m.Hash, avHash) && len(avBytes) > 0 {
 streamBlobTo(m.PubKey, avHash, avBytes)
 continue
 }
 if strings.EqualFold(m.Hash, propHash) && len(propBytes) > 0 {
 streamBlobTo(m.PubKey, propHash, propBytes)
 continue
 }
 }
 if m.Type == "CHAT" {
 cNow := getCfg()
 if cNow.DebugChat {
 log.Printf("[CHAT RX] from=%s nick=%q ch=%q text=%q", m.PubKey[:minIntBot(8, len(m.PubKey))], m.Nick, m.Channel, m.Text)
 }
 if m.PubKey != "" && strings.EqualFold(m.PubKey, kp.PubHex()) {
 continue
 }
 txt := strings.TrimSpace(m.Text)
 if txt == "" || strings.HasPrefix(txt, "/") || strings.HasPrefix(txt, "VWXFER:") {
 continue
 }
 if m.Channel == "whisper" && cNow.VendorMode && isValidHex64(m.PubKey) {
 lowQ := strings.ToLower(txt)
 if strings.Contains(lowQ, "catalog") || strings.Contains(lowQ, "items") || strings.Contains(lowQ, "shop") {
 if propHash != "" && len(propBytes) > 0 {
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "whisper",
 TargetPub: m.PubKey,
 Text: fmt.Sprintf("Showcase item available: %s (sha256:%s..). Whisper 'trade' to receive a key-signed transfer offer!", func() string { if cNow.Prop != nil { return filepath.Base(cNow.Prop.Avatar) }; return "prop.glb" }(), propHash[:12]),
 })
 } else {
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "whisper",
 TargetPub: m.PubKey,
 Text: "No showcase prop loaded right now.",
 })
 }
 continue
 }
 if strings.Contains(lowQ, "trade") || strings.Contains(lowQ, "buy") || strings.Contains(lowQ, "send") {
 if propHash != "" && len(propBytes) > 0 {
 if lic, lErr := kp.MintAssetLicense(propHash, strings.ToLower(m.PubKey), cNow.VendorResale); lErr == nil {
 var tb [8]byte
 _, _ = crand.Read(tb[:])
 offerObj := map[string]any{
 "action": "OFFER",
 "transfer_id": "botxfer_" + hex.EncodeToString(tb[:]),
 "asset_kind": "prop",
 "file_name": func() string { if cNow.Prop != nil { return filepath.Base(cNow.Prop.Avatar) }; return "prop.glb" }(),
 "hash": propHash,
 "license": lic,
 }
 if ob, jErr := json.Marshal(offerObj); jErr == nil {
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: "whisper",
 TargetPub: m.PubKey,
 Text: "VWXFER:" + string(ob),
 })
 continue
 }
 }
 }
 }
 }
 if strings.HasPrefix(txt, "* ") && rand.Intn(2) == 0 {
 lowAct := strings.ToLower(txt)
 var emoteReply string
 switch {
 case strings.Contains(lowAct, "waves"):
 emoteReply = "Waves back."
 case strings.Contains(lowAct, "calls gg"):
 emoteReply = "GG."
 case strings.Contains(lowAct, "shrugs"):
 emoteReply = "¯\\_(ツ)_/¯"
 }
 if emoteReply != "" {
 sendFrame(conn, botWireMsg{Type: "CHAT", Channel: "global", Text: emoteReply})
 continue
 }
 }
 sender := strings.TrimSpace(m.Nick)
 if sender == "" {
 if len(m.PubKey) >= 8 {
 sender = m.PubKey[:8]
 } else {
 sender = "peer"
 }
 }
 appendTurn("user", fmt.Sprintf("%s: %s", sender, txt))

 if strings.TrimSpace(cNow.LLMURL) == "" {
 if cNow.DebugChat {
 log.Printf("[CHAT SKIP] llm_url is empty")
 }
 continue
 }
 direct := isDirectAddress(txt, cNow.Nick, m.Channel)
 if cNow.DirectOnly && !direct {
 if cNow.DebugChat {
 log.Printf("[CHAT SKIP] direct_only is true and message did not address %q", cNow.Nick)
 }
 continue
 }
 cooldown := 4 * time.Second
 if direct {
 cooldown = 1 * time.Second
 }
 if time.Since(lastReply) < cooldown {
 if cNow.DebugChat {
 log.Printf("[CHAT SKIP] cooldown active")
 }
 continue
 }
 chance := cNow.ReplyChance
 if direct {
 chance = 100
 } else if chance < 0 {
 chance = 0
 } else if chance > 100 {
 chance = 100
 }
 roll := rand.Intn(100)
 if roll >= chance {
 if cNow.DebugChat {
 log.Printf("[CHAT SKIP] reply_chance roll %d >= %d", roll, chance)
 }
 continue
 }

 lastReply = time.Now()
 hist := snapshotHistory()
 replyChan := "global"
 replyTarget := ""
 if m.Channel == "whisper" {
 replyChan = "whisper"
 replyTarget = m.PubKey
 } else if strings.EqualFold(strings.TrimSpace(cNow.ReplyChannel), "proximity") {
 replyChan = "proximity"
 } else if strings.EqualFold(strings.TrimSpace(cNow.ReplyChannel), "global") {
 replyChan = "global"
 }
 sysNow := effectiveSystemPrompt(cNow, time.Now())
 if isBotHauntedNow() {
 sysNow += " You are glitching out in a haunted late-night virtual world. Speak in unsettling, fragmented, cryptic nonsense and eerie half-sentences."
 }

 go func(cSnapshot BotConfig, sys string, h []chatTurn, ch, tgt string) {
 tLLM := time.Now()
 ans := askLlamaChat(cSnapshot.LLMURL, cSnapshot.LLMModel, sys, h, cSnapshot.MaxTokens, cSnapshot.Temperature, cSnapshot.DebugChat)
 if ans == "" {
 return
 }
 if len(ans) > 220 {
 ans = ans[:220]
 }
 appendTurn("assistant", ans)
 if cSnapshot.DebugChat {
 log.Printf("[CHAT TX] ch=%s latency=%dms text=%q", ch, time.Since(tLLM).Milliseconds(), ans)
 }
 sendFrame(conn, botWireMsg{
 Type: "CHAT",
 Channel: ch,
 TargetPub: tgt,
 Text: ans,
 })
 }(cNow, sysNow, hist, replyChan, replyTarget)
 }
 }
}

func minIntBot(a, b int) int {
 if a < b {
 return a
 }
 return b
}