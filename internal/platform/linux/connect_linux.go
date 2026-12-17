//go:build linux

package linux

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
	"time"

	"github.com/jezek/xgb"
)

// connectDisplay uses XGB's normal local connection first. Some Linux
// environments expose only the abstract Unix socket, so authenticate that
// local socket with the same Xauthority cookie if the filesystem socket is
// unavailable. No TCP connection is attempted.
func connectDisplay(display string) (*xgb.Conn, bool) {
	if !localDisplay(display) {
		return nil, false
	}
	if c, err := xgb.NewConnDisplay(display); err == nil {
		return c, true
	}
	parts := strings.Split(display[1:], ".")
	number, err := strconv.Atoi(parts[0])
	if err != nil {
		return nil, false
	}
	cookie, ok := authorityCookie(strconv.Itoa(number))
	if !ok {
		return nil, false
	}
	conn, err := net.DialTimeout("unix", "@/tmp/.X11-unix/X"+strconv.Itoa(number), 2*time.Second)
	if err != nil {
		return nil, false
	}
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	c, err := xgb.NewConnNetWithCookieHex(conn, hex.EncodeToString(cookie))
	if err != nil {
		_ = conn.Close()
		return nil, false
	}
	_ = conn.SetDeadline(time.Time{})
	c.DisplayNumber = number
	if len(parts) == 2 {
		c.DefaultScreen, _ = strconv.Atoi(parts[1])
	}
	return c, true
}

// authorityCookie accepts only a local or wildcard MIT cookie for this
// display. It never reports authority file contents.
func authorityCookie(display string) ([]byte, bool) {
	path := os.Getenv("XAUTHORITY")
	if path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, false
		}
		path = filepath.Join(home, ".Xauthority")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 {
		return nil, false
	}
	host, err := os.Hostname()
	if err != nil {
		return nil, false
	}
	r := bytes.NewReader(raw)
	field := func() ([]byte, bool) {
		var n uint16
		if binary.Read(r, binary.BigEndian, &n) != nil {
			return nil, false
		}
		b := make([]byte, int(n))
		_, err := io.ReadFull(r, b)
		return b, err == nil
	}
	for r.Len() > 0 {
		var family uint16
		if binary.Read(r, binary.BigEndian, &family) != nil {
			return nil, false
		}
		addr, aok := field()
		number, nok := field()
		name, namok := field()
		data, dok := field()
		if !aok || !nok || !namok || !dok {
			return nil, false
		}
		if (family == 65535 || family == 256 && string(addr) == host) && (len(number) == 0 || string(number) == display) &&
			string(name) == "MIT-MAGIC-COOKIE-1" && len(data) == 16 {
			return data, true
		}
	}
	return nil, false
}
