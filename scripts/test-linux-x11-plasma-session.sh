#!/bin/sh
# Run inside the private Xvfb and private D-Bus session.
set -eu
export XDG_CURRENT_DESKTOP=KDE XDG_SESSION_DESKTOP=KDE XDG_SESSION_TYPE=x11
export KDE_FULL_SESSION=true KDE_SESSION_VERSION=5
export GDK_BACKEND=x11 QT_QPA_PLATFORM=xcb QT_QUICK_BACKEND=software
export KWIN_COMPOSE=N LIBGL_ALWAYS_SOFTWARE=1
processes=
start() {
  name=$1
  shift
  setsid "$@" >"$XDG_RUNTIME_DIR/$name.log" 2>&1 &
  processes="$! $processes"
}
cleanup() {
  for pid in $processes; do /bin/kill -TERM -- "-$pid" 2>/dev/null || :; done
  for pid in $processes; do wait "$pid" 2>/dev/null || :; done
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
start kwin kwin_x11 --replace
i=0
until xprop -root _NET_SUPPORTING_WM_CHECK 2>/dev/null | grep -q 'window id'; do
  [ "$i" -lt 150 ] || { echo 'KWin X11 did not start' >&2; exit 1; }
  sleep 0.1
  i=$((i+1))
done
start shell plasmashell --no-respawn
start xembed xembedsniproxy
export PASTESLOT_X11_DESKTOP=plasma
if [ "${PASTESLOT_X11_ADAPTER_ONLY:-}" = 1 ]; then
  go test -count=1 -timeout 90s -run '^TestPrivateDesktopAdapter$' -v ./internal/platform/linux
else
  go test -count=1 -timeout 90s -run '^TestPrivatePlasmaDesktop$' -v ./internal/linuxx11probe
fi
