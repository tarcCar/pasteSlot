//go:build windows

package main

import (
	"log"
	"pasteslot/internal/platform"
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
	for event := range tray.Events() {
		switch event.Action {
		case platform.TrayOpenSettings:
			log.Print("Settings action selected.")
		case platform.TrayOpenPaste:
			log.Print("Open paste popup action selected.")
		case platform.TrayQuit:
			return
		}
	}
}
