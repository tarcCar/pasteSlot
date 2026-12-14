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

For a release build, set version provenance with Go linker flags. Keep the values free of spaces so PowerShell passes them as one argument:

```powershell
$version = '0.1.0'
$commit = (git rev-parse --short HEAD)
$buildTime = (Get-Date -AsUTC -Format "yyyy-MM-ddTHH:mm:ssZ")
$ldflags = "-s -w -H=windowsgui -X=pasteslot/internal/buildinfo.Version=$version -X=pasteslot/internal/buildinfo.Commit=$commit -X=pasteslot/internal/buildinfo.BuildTime=$buildTime"
go build -trimpath -ldflags=$ldflags -o pasteslot.exe ./cmd/pasteslot
```

Run `pasteslot.exe -version` to display the embedded version, commit, and build time in a Windows message box. Unset linker values use `dev` and `unknown` defaults. This runtime metadata is separate from Windows executable version resources and installer metadata, which are release packaging work.

## Current source layout

- `cmd/pasteslot/main_windows.go` is the Windows-only executable entry point and GOUI prototype bootstrap.
- `internal/buildinfo/` holds content-free version provenance for the executable.
- `internal/platform/windows/` owns the current Windows integration prototypes.
- `cmd/tray-prototype/` contains the standalone tray prototype.

The shared core and configuration packages are present, while the executable remains a Windows-only prototype. Compilation is not a platform support claim. See `docs/TASKS.md` for the implementation and acceptance sequence.

The current executable remains a proof-of-concept bootstrap with sample UI and Windows hotkey/copy/paste prototypes. It acquires a Windows-session named mutex before startup so a second process does not compete for native resources. The shared app core, tray lifecycle, and persistent configuration are not yet wired into this executable, and this behavior does not establish Windows product support.

Project requirements and implementation guidance are in [`docs/`](docs/).
