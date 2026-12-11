# PasteSlot

Windows-first Go desktop application for permanent text slots.

## Development bootstrap

- Go 1.24 or newer
- GOUI v0.8.2 (pinned in `go.mod`)

Run from Windows PowerShell:

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/pasteslot
```

Build a Windows GUI executable:

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags="-s -w -H=windowsgui" -o pasteslot.exe ./cmd/pasteslot
```

The current entry point is only a GOUI window bootstrap. It does not yet register global shortcuts, create a tray icon, access the clipboard, or paste text. Validate the GOUI window behavior and Windows integration in the proof-of-concept tasks before adding the application core.

Project requirements and implementation guidance are in [`docs/`](docs/).
