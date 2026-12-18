# PasteSlot

Windows-first Go desktop application for permanent text slots.

See the [user guide](docs/USER_GUIDE.md) for slot usage, JSON configuration, privacy, permissions, and Windows limitations.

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

## Windows portable package

From the repository root on Windows x64, run

```powershell
./packaging/windows/build.ps1
./packaging/windows/test.ps1
```

The build creates `dist/PasteSlot-<version>-windows-amd64.zip` with the GUI
executable and installation/removal instructions. It uses the version in
`packaging/windows/VERSION`, embeds the Git commit and UTC build time, and
checks the executable's Windows version resources. An existing archive is
never overwritten. Use `-OutputDirectory <path>` to choose another output
directory. The regular build does not enable the save acceptance tag.

Extract the archive into a user-writable folder and run `pasteslot.exe`.
Before moving or removing the app, disable Start on Login and quit from the
tray. Deleting the app leaves the separate configuration intact. See
[the packaged instructions](packaging/windows/README.txt) for details.
The JSON is plain text and is not encrypted. Native acceptance gaps remain
recorded in [the task list](docs/TASKS.md).

Run `pasteslot.exe -version` to display the runtime version, commit, and build
time in a Windows message box. Unset linker values in development builds use
`dev` and `unknown`.

### Icon and version resources

The original icon source is `packaging/windows/icon_gen.go`. To regenerate
the ICO, run `go run icon_gen.go` from `packaging/windows`. Edit
`packaging/windows/VERSION` for a new numeric major.minor.patch release, then
run `./packaging/windows/generate-resource.ps1` from the repository root.
Regeneration requires MinGW-w64 GNU `windres` and its C preprocessor on PATH.
GNU binutils is GPL-licensed and is a generation-time tool only. Commit the
updated ICO and `cmd/pasteslot/resource_windows_amd64.syso` with the source.
Ordinary Go builds use the checked-in resource and need no resource compiler.
The Windows tray also uses this ICO. Rebuilding PasteSlot includes the updated
tray artwork directly from `packaging/windows/pasteslot.ico`.

## Current source layout

- `cmd/pasteslot/main_windows.go` is the Windows-only executable entry point and GOUI prototype bootstrap.
- `internal/buildinfo/` holds content-free version provenance for the executable.
- `internal/platform/windows/` owns the current Windows integration prototypes.
- `cmd/tray-prototype/` contains the standalone tray prototype.

The shared core and configuration packages are present, while the executable remains a Windows-only prototype. Compilation is not a platform support claim. See `docs/TASKS.md` for the implementation and acceptance sequence.

The executable wires the shared configuration, tray, paste workflow, settings, and Windows shortcut adapters. Selected-text saving remains gated behind the acceptance build tag while native save and paste checks are incomplete. This prototype and its successful builds do not establish Windows product support.

Project requirements and implementation guidance are in [`docs/`](docs/).
