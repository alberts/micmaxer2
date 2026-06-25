#!/usr/bin/env bash
# Run MicMaxer2 with live trace logging and tail the log file.
# Use this while lowering volume in System Settings to see whether events fire.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

LOG="$HOME/Library/Logs/MicMaxer2/trace.log"
STDOUT="/tmp/micmaxer-stdout.log"

killall MicMaxer2 2>/dev/null || true
killall MicMaxer2.debug 2>/dev/null || true
sleep 1

echo "Building debug binary..."
go build -gcflags="all=-N -l" -o /tmp/MicMaxer2.debug .

mkdir -p "$(dirname "$LOG")"
: > "$LOG"
: > "$STDOUT"

echo "Starting MicMaxer2 (pid will be in trace log)..."
MICMAXER_TRACE=1 /tmp/MicMaxer2.debug >>"$STDOUT" 2>&1 &
APP_PID=$!
echo "MicMaxer2.debug pid=$APP_PID"
echo "stdout: $STDOUT"
echo "trace:  $LOG"
echo ""
echo "Lower your mic volume in System Settings now."
echo "In another terminal, attach lldb:"
echo "  $ROOT/scripts/lldb-attach.sh $APP_PID"
echo ""
echo "Or simulate a volume drop:"
echo "  go run ./tools/setinputvol BuiltInMicrophoneDevice 0.15"
echo ""
echo "--- trace log (Ctrl+C to stop tail, app keeps running) ---"
tail -f "$LOG"
