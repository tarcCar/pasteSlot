#!/bin/sh
# Run from the repository root with Go, Xvfb and xauth available.
set -eu
command -v go >/dev/null
GOPATH=$(go env GOPATH)
GOCACHE=$(go env GOCACHE)
export GOPATH GOCACHE
command -v xauth >/dev/null
xvfb=${XVFB_BIN:-Xvfb}
command -v "$xvfb" >/dev/null
private=$(mktemp -d)
server=
cleanup() {
  if [ -n "$server" ] && kill -0 "$server" 2>/dev/null; then
    kill "$server" 2>/dev/null || :
    wait "$server" 2>/dev/null || :
  fi
  # Desktop services can briefly write while their session exits.
  for attempt in 1 2 3 4 5; do
    rm -rf "$private" 2>/dev/null && break
    sleep 0.1
  done
  [ ! -e "$private" ] || echo "Private lab directory cleanup incomplete" >&2
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
display=
for n in $(seq 97 119); do
  if [ ! -e "/tmp/.X$n-lock" ] && [ ! -e "/tmp/.X11-unix/X$n" ]; then
    display=:$n
    break
  fi
done
[ -n "$display" ] || { echo 'No free test display' >&2; exit 1; }
mkdir -m 700 "$private/home" "$private/runtime" "$private/config" "$private/cache" "$private/data"
export XAUTHORITY="$private/authority"
touch "$XAUTHORITY"
chmod 600 "$XAUTHORITY"
cookie=$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')
xauth -f "$XAUTHORITY" add "$display" . "$cookie"
unset cookie
"$xvfb" "$display" -screen 0 1024x768x24 -nolisten tcp -noreset -auth "$XAUTHORITY" >"$private/server.log" 2>&1 &
server=$!
n=${display#:}
socket_ready() {
  [ -S "/tmp/.X11-unix/X$n" ] || awk -v name="@/tmp/.X11-unix/X$n" '$NF==name { found=1 } END { exit !found }' /proc/net/unix
}
i=0
while { [ ! -e "/tmp/.X$n-lock" ] || ! socket_ready; } && kill -0 "$server" 2>/dev/null && [ "$i" -lt 100 ]; do
  sleep 0.1
  i=$((i+1))
done
socket_ready && [ -r "/tmp/.X$n-lock" ] && [ "$(tr -d ' ' < "/tmp/.X$n-lock")" = "$server" ] && kill -0 "$server" 2>/dev/null || {
  echo 'Private X server failed to start' >&2
  cat "$private/server.log" >&2
  exit 1
}
export DISPLAY="$display" PASTESLOT_X11_TEST_DISPLAY="$display" PASTESLOT_X11_PRIVATE_TEST=1
export XDG_RUNTIME_DIR="$private/runtime" XDG_CONFIG_HOME="$private/config" XDG_CACHE_HOME="$private/cache" XDG_DATA_HOME="$private/data"
export HOME="$private/home"
unset WAYLAND_DISPLAY DBUS_SESSION_BUS_ADDRESS
if [ "${PASTESLOT_X11_DESKTOP:-}" = xfce ]; then
  dbus-run-session -- sh scripts/test-linux-x11-xfce-session.sh
elif [ "${PASTESLOT_X11_DESKTOP:-}" = plasma ]; then
  dbus-run-session -- sh scripts/test-linux-x11-plasma-session.sh
else
  go test -count=1 -timeout 60s ./internal/linuxx11probe
  go test -count=1 -timeout 60s -v ./internal/platform/linux
fi
