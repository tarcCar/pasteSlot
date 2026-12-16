//go:build darwin && cgo

package darwin

/*
#cgo LDFLAGS: -framework ServiceManagement
#include "bridge.h"
*/
import "C"

type macLoginService struct{}

func (macLoginService) status() int { return int(C.ps_login_status()) }
func (macLoginService) set(enabled bool) bool {
	var value C.int
	if enabled {
		value = 1
	}
	return C.ps_login_set(value) != 0
}
func newLoginService() loginService { return macLoginService{} }
