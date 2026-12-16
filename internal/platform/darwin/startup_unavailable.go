//go:build !darwin || !cgo

package darwin

func newLoginService() loginService { return nil }
