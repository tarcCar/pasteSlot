#!/bin/sh
# Run inside the private Xvfb and private D-Bus session created by the WSL test.
set -eu
export XDG_CURRENT_DESKTOP=XFCE XDG_SESSION_DESKTOP=xfce XDG_SESSION_TYPE=x11
export GDK_BACKEND=x11 QT_QPA_PLATFORM=xcb
setsid xfce4-session >"$XDG_RUNTIME_DIR/xfce.log" 2>&1 &
session=$!
cleanup() {
  /bin/kill -TERM -- "-$session" 2>/dev/null || :
  wait "$session" 2>/dev/null || :
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
i=0
until xprop -root _NET_SUPPORTING_WM_CHECK 2>/dev/null | grep -q 'window id' ; do
  kill -0 "$session" 2>/dev/null && [ "$i" -lt 150 ] || {
    echo 'Xfce window manager did not start' >&2
    exit 1
  }
  sleep 0.1
  i=$((i+1))
done
export PASTESLOT_X11_DESKTOP=xfce
if [ "${PASTESLOT_X11_ADAPTER_ONLY:-}" = 1 ]; then
  go test -count=1 -timeout 90s -run '^TestPrivateDesktopAdapter$' -v ./internal/platform/linux
else
  go test -count=1 -timeout 90s -run '^TestPrivateXfceDesktop$' -v ./internal/linuxx11probe
fi
