//go:build windows

package main

import (
	"log"
	"pasteslot/internal/platform/windows"
)

func main() {
	tray, err := windows.StartTray()
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		if e := tray.Close(); e != nil {
			log.Printf("tray cleanup: %v", e)
		}
	}()
	log.Print("PasteSlot tray prototype started; open its notification-area menu.")
	for action := range tray.Events() {
		switch action {
		case windows.TraySampleAction:
			log.Print("Sample action selected.")
		case windows.TrayQuitAction:
			return
		}
	}
}
