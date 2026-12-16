//go:build !darwin || !cgo

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "macOS prototype requires macOS with cgo and Xcode command-line tools")
	os.Exit(1)
}
