#!/bin/bash
# Builds the Go core into Flightcore.xcframework for the iOS app.
#
# Run by the "GoCore" target's build phase in Xcode, or by hand:
#   ios/scripts/build-core.sh
#
# Everything it prints also goes to ios/build/go.log, so a failed Xcode build
# can be read without opening the build report.

set -uo pipefail

IOS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
REPO_DIR="$(cd "$IOS_DIR/.." && pwd)"
OUT_DIR="$IOS_DIR/build"
LOG="$OUT_DIR/go.log"
FRAMEWORK="$OUT_DIR/Flightcore.xcframework"

mkdir -p "$OUT_DIR"
: > "$LOG"
exec > >(tee -a "$LOG") 2>&1

# Xcode runs scripts with a minimal PATH; add the usual Go locations.
export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$HOME/go/bin:$PATH"

fail() { echo "error: $*"; exit 1; }

command -v go >/dev/null || fail "go not found. Install it with: brew install go"
echo "== $(go version)"
cd "$REPO_DIR"

echo "== go vet"
go vet ./internal/... ./mobile/... || fail "go vet failed"

if ! command -v gomobile >/dev/null; then
  echo "== installing gomobile"
  go install golang.org/x/mobile/cmd/gomobile@latest || fail "could not install gomobile"
  go install golang.org/x/mobile/cmd/gobind@latest || fail "could not install gobind"
fi
if ! go list -m golang.org/x/mobile >/dev/null 2>&1; then
  echo "== adding golang.org/x/mobile to go.mod (gomobile bind needs it)"
  go get golang.org/x/mobile/bind || fail "go get golang.org/x/mobile/bind failed"
fi

# Skip the bind when nothing it depends on has changed since the last one.
STAMP="$OUT_DIR/.core-stamp"
NEW_STAMP="$(find internal mobile go.mod go.sum -name '*.go' -o -name 'go.mod' -o -name 'go.sum' | sort | xargs shasum | shasum | cut -d' ' -f1)"
if [ -d "$FRAMEWORK" ] && [ -f "$STAMP" ] && [ "$(cat "$STAMP")" = "$NEW_STAMP" ]; then
  echo "== Flightcore.xcframework up to date"
  exit 0
fi

echo "== gomobile bind"
gomobile bind -target ios,iossimulator -iosversion 17.0 -o "$FRAMEWORK" ./mobile/flightcore \
  || fail "gomobile bind failed"
echo "$NEW_STAMP" > "$STAMP"
echo "== built $FRAMEWORK"
