//go:build !linux

package main

import "fmt"

func main() { fmt.Println("X11 prototype requires Linux") }
