//go:build linux

package linux

import (
	"sync"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xfixes"
	"github.com/jezek/xgb/xproto"
)

// XGB registers extension event decoders in a process-wide map. Initialize
// XFixes before this adapter starts consuming events and avoid rewriting that
// map for subsequent connections. Different event bases cannot share it.
var fixesRegistry struct {
	sync.Mutex
	initialized          bool
	eventBase, errorBase byte
}

func initFixes(c *xgb.Conn) bool {
	fixesRegistry.Lock()
	defer fixesRegistry.Unlock()
	reply, err := xproto.QueryExtension(c, 6, "XFIXES").Reply()
	if err != nil || reply == nil || !reply.Present {
		return false
	}
	if !fixesRegistry.initialized {
		if xfixes.Init(c) != nil {
			return false
		}
		fixesRegistry.initialized = true
		fixesRegistry.eventBase = reply.FirstEvent
		fixesRegistry.errorBase = reply.FirstError
		return true
	}
	if reply.FirstEvent != fixesRegistry.eventBase || reply.FirstError != fixesRegistry.errorBase {
		return false
	}
	c.ExtLock.Lock()
	c.Extensions["XFIXES"] = reply.MajorOpcode
	c.ExtLock.Unlock()
	return true
}
