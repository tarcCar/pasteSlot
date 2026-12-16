//go:build !darwin || !cgo

package darwin

func newBackend(*Adapter) backend { return nil }
