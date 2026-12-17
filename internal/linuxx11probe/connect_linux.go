//go:build linux

package linuxx11probe

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// connect supports WSL's read-only X11 socket directory. Xvfb may then
// expose only its Linux abstract socket. Both paths still use Xauthority.
func connect(display string) (*xgb.Conn, error) {
	if !privateServer(display) {
		return nil, errProtocol
	}
	if c, err := xgb.NewConnDisplay(display); err == nil {
		if c.DefaultScreen < 0 || c.DefaultScreen >= len(xproto.Setup(c).Roots) {
			c.Close()
			return nil, errProtocol
		}
		return c, nil
	}
	parts := strings.Split(strings.TrimPrefix(display, ":"), ".")
	number, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil, errProtocol
	}
	cookie, err := authorityCookie(strconv.Itoa(number))
	if err != nil {
		return nil, errProtocol
	}
	conn, err := net.DialTimeout("unix", "@/tmp/.X11-unix/X"+strconv.Itoa(number), 2*time.Second)
	if err != nil {
		return nil, errProtocol
	}
	c, err := xgb.NewConnNetWithCookieHex(conn, hex.EncodeToString(cookie))
	if err != nil {
		conn.Close()
		return nil, errProtocol
	}
	c.DisplayNumber = number
	if len(parts) == 2 {
		c.DefaultScreen, _ = strconv.Atoi(parts[1])
	}
	if c.DefaultScreen < 0 || c.DefaultScreen >= len(xproto.Setup(c).Roots) {
		c.Close()
		return nil, errProtocol
	}
	return c, nil
}

// privateServer refuses shared desktops. The harness starts an authenticated,
// local-only Xvfb under the current user.
func privateServer(display string) bool {
	if !IsolatedDisplay(display) {
		return false
	}
	number := strings.Split(strings.TrimPrefix(display, ":"), ".")[0]
	n, err := strconv.Atoi(number)
	if err != nil {
		return false
	}
	number = strconv.Itoa(n)
	lock, err := os.ReadFile("/tmp/.X" + number + "-lock")
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(lock)))
	if err != nil || pid <= 1 {
		return false
	}
	proc := "/proc/" + strconv.Itoa(pid)
	info, err := os.Stat(proc)
	if err != nil {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		return false
	}
	raw, err := os.ReadFile(proc + "/cmdline")
	if err != nil {
		return false
	}
	args := strings.Split(string(raw), "\x00")
	if len(args) < 2 || filepath.Base(args[0]) != "Xvfb" {
		return false
	}
	authInfo, err := os.Stat(os.Getenv("XAUTHORITY"))
	if err != nil || authInfo.Mode().Perm()&0077 != 0 {
		return false
	}
	var displayOK, authOK, tcpDisabled bool
	for i, arg := range args {
		if arg == "-ac" || arg == "-listen" && i+1 < len(args) && args[i+1] == "tcp" {
			return false
		}
		if arg == ":"+number {
			displayOK = true
		}
		if i+1 < len(args) && arg == "-auth" {
			other, err := os.Stat(args[i+1])
			authOK = err == nil && os.SameFile(authInfo, other)
		}
		if i+1 < len(args) && arg == "-nolisten" && args[i+1] == "tcp" {
			tcpDisabled = true
		}
	}
	return displayOK && authOK && tcpDisabled
}

func authorityCookie(display string) ([]byte, error) {
	file := os.Getenv("XAUTHORITY")
	if file == "" {
		return nil, errProtocol
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, errProtocol
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 {
		return nil, errProtocol
	}
	reader := bytes.NewReader(raw)
	hostname, err := os.Hostname()
	if err != nil {
		return nil, errProtocol
	}
	readField := func() ([]byte, error) {
		var size uint16
		if binary.Read(reader, binary.BigEndian, &size) != nil {
			return nil, errProtocol
		}
		data := make([]byte, int(size))
		_, err := io.ReadFull(reader, data)
		return data, err
	}
	for reader.Len() > 0 {
		var family uint16
		if binary.Read(reader, binary.BigEndian, &family) != nil {
			return nil, errProtocol
		}
		addr, e1 := readField()
		disp, e2 := readField()
		name, e3 := readField()
		data, e4 := readField()
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			return nil, errProtocol
		}
		if (family == 65535 || family == 256 && string(addr) == hostname) &&
			(len(disp) == 0 || string(disp) == display) && string(name) == "MIT-MAGIC-COOKIE-1" && len(data) == 16 {
			return data, nil
		}
	}
	return nil, errProtocol
}
