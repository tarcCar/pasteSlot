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

The normal Windows build keeps the save shortcut disabled until the native acceptance checks in `docs/SPEC.md` pass. To save text from Sublime Text or another editor today, copy the selection, open **Settings** in PasteSlot, paste into a slot’s **Text** field, and click **Save settings**.

To build an executable for manual acceptance checks, add the acceptance tag:

```powershell
$env:CGO_ENABLED = '0'
go build -tags=pasteslot_save_acceptance -trimpath -ldflags="-s -w -H=windowsgui" -o pasteslot-acceptance.exe ./cmd/pasteslot
```

Do not use the tagged executable as a regular build; automated tests and successful compilation do not establish native acceptance or Windows support.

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

The executable wires the shared configuration, tray, paste workflow, settings, and Windows shortcut adapters. Selected-text saving remains gated behind the acceptance build tag while native save and paste checks are incomplete. This prototype and its successful builds do not establish Windows product support.

Project requirements and implementation guidance are in [`docs/`](docs/).
