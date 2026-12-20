<p align="center">
  <img src="internal/ui/pasteslot.png" alt="PasteSlot icon" width="96">
</p>
<h1 align="center">PasteSlot</h1>
<p align="center">Ten reusable text slots, one paste shortcut.</p>
<p align="center">
  <a href="README.md">English</a> |
  <a href="README.br.md">Português (Brasil)</a>
</p>

## Quick demo

[![The PasteSlot picker open over Chrome](docs/demo-preview.jpg)](docs/example.mp4)

[Watch the PasteSlot demo (MP4)](docs/example.mp4)

---

## Installation

On Windows x64, install Git and Go 1.24 or newer. From the repository root,
run this in PowerShell to build the portable ZIP.

```powershell
./packaging/windows/build.ps1
```

## Desktop app

Extract `dist/PasteSlot-<version>-windows-amd64.zip` to a folder you own and
run `pasteslot.exe`. The ZIP includes installation and removal instructions and
third-party notices. See the [packaged instructions](packaging/windows/README.txt).

| Platform | Status |
| --- | --- |
| Windows x64 | Portable build available from source. Native acceptance checks are ongoing. |
| macOS | [Experimental adapter](docs/MACOS_FEASIBILITY.md) |
| Linux | [Experimental X11 adapter and Wayland investigation](docs/LINUX_FEASIBILITY.md) |

## How to use PasteSlot

PasteSlot starts with ten empty slots for snippets such as email addresses,
commands, and templates.

1. Right-click the PasteSlot icon in the Windows system tray and choose **Settings**. If the icon is hidden, open the tray overflow. You can also use **Settings** in the PasteSlot window.
2. In **Slots**, select **Slot 1**. Give it a name such as `Greeting`, type or paste `Hello from PasteSlot!` into **Text**, and leave the quick key set to **1**.
3. Click **Save settings**. Once the save succeeds, close Settings.
4. Open Notepad or another text field and click where you want to insert the text.
5. Press **Ctrl+Shift+V** to open the picker. Press **1**, click **Greeting**, or use the arrow keys and **Enter**. Press **Esc** to dismiss the picker without pasting.

To save existing text, copy it from its source and paste it into a slot’s **Text** field in Settings. Selected-text saving with **Ctrl+Shift+C** is disabled in the normal build pending Windows acceptance checks.

The default quick keys are **1–9** and **0**. Edit them in **Slots**, change the global paste shortcut in **Shortcuts**, or set the theme and **Start on Login** in **Preferences**. Choose **Quit** from the tray to close PasteSlot. If you plan to move or remove the executable, turn off **Start on Login** first.

## Documentation

- Short single-line slots are typed directly, leaving the clipboard untouched. Longer text and text with line breaks or tabs use clipboard paste. PasteSlot skips clipboard paste if the current clipboard contains formats it cannot preserve.
- PasteSlot stores slots and settings in `%APPDATA%\PasteSlot\config.json`. The file contains unencrypted plain text and remains after removing the app. PasteSlot has no clipboard history, account, telemetry, or network dependency. See the [user guide](docs/USER_GUIDE.md) for configuration and recovery.
- Direct typing has been verified in Notepad and Chrome’s address bar. Native clipboard restoration, additional target apps, and full Windows acceptance still have open checks. See the [Windows verification record](docs/TASKS.md#windows-direct-typing--2026-12-18).

## Development

PasteSlot uses Go 1.24 or newer and pins GOUI v0.8.2 in `go.mod`. Run from Windows PowerShell.

```powershell
$env:CGO_ENABLED = '0'
go run ./cmd/pasteslot
```

To build a standalone GUI executable or verify the portable package, use the corresponding command below.

```powershell
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags="-s -w -H=windowsgui" -o pasteslot.exe ./cmd/pasteslot
./packaging/windows/test.ps1
```

The packaging script reads the version from `packaging/windows/VERSION`, embeds the Git commit and UTC build time, and checks the executable’s Windows version resources. Use `-OutputDirectory <path>` to choose a different destination. The script refuses to overwrite an existing archive. Run `./pasteslot.exe -version` from the executable’s folder to view build details.

For native selected-text capture testing, build the acceptance executable and follow the [Windows acceptance criteria](docs/SPEC.md#8-acceptance-criteria).

```powershell
$env:CGO_ENABLED = '0'
go build -tags=pasteslot_save_acceptance -trimpath -ldflags="-s -w -H=windowsgui" -o pasteslot-acceptance.exe ./cmd/pasteslot
```

### Icon and version resources

To regenerate the icon, run `go run icon_gen.go` from `packaging/windows`. After changing the icon or `packaging/windows/VERSION`, run `./packaging/windows/generate-resource.ps1` from the repository root. Regeneration requires MinGW-w64 GNU `windres` and its C preprocessor on PATH. Ordinary builds use the checked-in resources. Commit the updated ICO and `cmd/pasteslot/resource_windows_amd64.syso` with the source.

See the [architecture](docs/ARCHITECTURE.md), [code guide](docs/CodeGuide.md), and [task list](docs/TASKS.md) for implementation details.
