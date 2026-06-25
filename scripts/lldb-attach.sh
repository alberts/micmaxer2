#!/usr/bin/env bash
# Attach lldb to a running MicMaxer2 and break on volume-change paths.
# Usage:
#   ./scripts/lldb-attach.sh              # attach to MicMaxer2 in /Applications
#   ./scripts/lldb-attach.sh <pid>        # attach to specific PID
#   ./scripts/lldb-attach.sh --build      # build debug binary first, then attach
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if [[ "${1:-}" == "--build" ]]; then
  echo "Building debug binary..."
  go build -gcflags="all=-N -l" -o /tmp/MicMaxer2.debug .
  shift
fi

PID="${1:-}"
if [[ -z "$PID" ]]; then
  PID="$(pgrep -f '/tmp/MicMaxer2.debug' | head -1 || pgrep -x MicMaxer2 | head -1 || true)"
fi

if [[ -z "$PID" ]]; then
  echo "MicMaxer2 is not running. Start it first:"
  echo "  open /Applications/MicMaxer2.app"
  echo "or run a debug build from the terminal:"
  echo "  MICMAXER_TRACE=1 /tmp/MicMaxer2.debug"
  exit 1
fi

echo "Attaching lldb to MicMaxer2 pid=$PID"
echo "Breakpoints:"
echo "  volume_change_listener (Core Audio callback)"
echo "  main.handleVolumeChangeEvent (Go handler)"
echo "  coreaudio_ensure_input_maxed (volume restore)"
echo ""
echo "In another terminal, lower mic volume:"
echo "  go run ./tools/setinputvol BuiltInMicrophoneDevice 0.15"
echo "or drag the slider in System Settings > Sound > Input."
echo ""

lldb -p "$PID" \
  -o "breakpoint set -n volume_change_listener" \
  -o "breakpoint set -n main.handleVolumeChangeEvent" \
  -o "breakpoint set -n coreaudio_ensure_input_maxed" \
  -o "breakpoint command add 1 -o 'bt 5' -o 'continue'" \
  -o "breakpoint command add 2 -o 'bt 8' -o 'continue'" \
  -o "breakpoint command add 3 -o 'frame variable device_uid volume' -o 'continue'" \
  -o "continue"
