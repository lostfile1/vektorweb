#!/bin/sh
set -eu

# VektorWeb build script (POSIX sh compatible for Linux, FreeBSD, OpenBSD)
# Builds vektorweb-client, vektorweb-relay, and vektorweb-bot into ./bin/

ROOT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
cd "$ROOT_DIR"

BIN_DIR="${BIN_DIR:-$ROOT_DIR/bin}"
mkdir -p "$BIN_DIR"

# Optional: if versioned source files exist in repo root, sync them into cmd/*/main.go
# when TARGET_SYNC=1 is passed (e.g., TARGET_SYNC=1 ./build.sh)
if [ "${TARGET_SYNC:-0}" = "1" ]; then
    [ -f "$ROOT_DIR/vektorweb_client_v062.go" ] && mkdir -p "$ROOT_DIR/cmd/vektorweb-client" && cp "$ROOT_DIR/vektorweb_client_v062.go" "$ROOT_DIR/cmd/vektorweb-client/main.go"
    [ -f "$ROOT_DIR/vektorweb_relay_v039.go" ] && mkdir -p "$ROOT_DIR/cmd/vektorweb-relay" && cp "$ROOT_DIR/vektorweb_relay_v039.go" "$ROOT_DIR/cmd/vektorweb-relay/main.go"
    if [ -f "$ROOT_DIR/vektorweb_bot_v2_2.go" ]; then
        mkdir -p "$ROOT_DIR/cmd/vektorweb-bot" && cp "$ROOT_DIR/vektorweb_bot_v2_2.go" "$ROOT_DIR/cmd/vektorweb-bot/main.go"
    elif [ -f "$ROOT_DIR/vektorweb_bot_v2.go" ]; then
        mkdir -p "$ROOT_DIR/cmd/vektorweb-bot" && cp "$ROOT_DIR/vektorweb_bot_v2.go" "$ROOT_DIR/cmd/vektorweb-bot/main.go"
    fi
fi

# OpenBSD / FreeBSD / Linux Cgo helper flags for raylib-go
OS_NAME="$(uname -s)"
case "$OS_NAME" in
    OpenBSD)
        export CGO_CFLAGS="${CGO_CFLAGS:--I/usr/X11R6/include -I/usr/local/include}"
        export CGO_LDFLAGS="${CGO_LDFLAGS:--L/usr/X11R6/lib -L/usr/local/lib}"
        ;;
    FreeBSD)
        export CGO_CFLAGS="${CGO_CFLAGS:--I/usr/local/include}"
        export CGO_LDFLAGS="${CGO_LDFLAGS:--L/usr/local/lib}"
        ;;
esac

echo "==> Building vektorweb-relay..."
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$BIN_DIR/vektorweb-relay" ./cmd/vektorweb-relay

if [ -d "$ROOT_DIR/cmd/vektorweb-bot" ]; then
    echo "==> Building vektorweb-bot..."
    CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$BIN_DIR/vektorweb-bot" ./cmd/vektorweb-bot
fi

if [ "${RELAY_ONLY:-0}" != "1" ]; then
    echo "==> Building vektorweb-client..."
    CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o "$BIN_DIR/vektorweb-client" ./cmd/vektorweb-client
fi

echo "==> Build complete! Binaries in $BIN_DIR:"
ls -lh "$BIN_DIR"
