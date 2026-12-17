//go:build linux

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"pasteslot/internal/linuxx11probe"
)

func main() {
	display := flag.String("display", "", "explicit private X11 display, for example :97")
	snapshot := flag.Bool("allow-text-snapshot", false, "allow reoffering synthetic clipboard text until the probe exits")
	flag.Parse()
	if !linuxx11probe.IsolatedDisplay(*display) {
		fmt.Fprintln(os.Stderr, "An explicit private, nonzero X11 display is required")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := linuxx11probe.Run(ctx, linuxx11probe.Options{Display: *display, AllowTextSnapshot: *snapshot,
		Report: func(message string) { fmt.Println(message) }})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
