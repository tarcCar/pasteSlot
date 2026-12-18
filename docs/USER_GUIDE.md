# PasteSlot user guide

PasteSlot stores reusable text in local slots. The current Windows build provides a tray menu and a shared slot picker. Native acceptance remains incomplete, and macOS and Linux adapters are not available.

## Use slots

Open **Settings** from the tray. Select a slot under **Slots** to edit its name, text and quick key. Use **Shortcuts** and **Preferences** for the other controls, then select **Save settings**. Edits remain available while switching sections. Text can contain multiple lines and Unicode. To paste, focus the destination, press **Ctrl+Shift+V**, and choose a nonempty slot by clicking it, pressing its quick key, or using the arrow keys and Enter. Escape cancels. The initial quick keys are 1 through 9 and 0 for slots 1 through 10.

The configured save shortcut defaults to **Ctrl+Shift+C**. Selected-text capture is disabled in the normal build pending native acceptance. To save text today, copy it in the source application, open Settings, paste it into a slot’s Text field, and select **Save settings**. The `pasteslot_save_acceptance` build tag is for native testing only.

## Configuration

On Windows the file is normally `%APPDATA%\PasteSlot\config.json`. Defaults initially exist in memory. Saving settings creates the file if it does not exist. Quit PasteSlot before editing the file directly, back it up first, and restart to load changes. There is no live reload.

The complete version 1 defaults are shown below. Keep all fields and use valid JSON. Slot text is a string, so encode line breaks as `\n` and escape backslashes and double quotes as `\\` and `\"`.

```json
{
  "version": 1,
  "slots": [
    {"id": "slot-1", "name": "Slot 1", "text": "", "quick_key": "1"},
    {"id": "slot-2", "name": "Slot 2", "text": "", "quick_key": "2"},
    {"id": "slot-3", "name": "Slot 3", "text": "", "quick_key": "3"},
    {"id": "slot-4", "name": "Slot 4", "text": "", "quick_key": "4"},
    {"id": "slot-5", "name": "Slot 5", "text": "", "quick_key": "5"},
    {"id": "slot-6", "name": "Slot 6", "text": "", "quick_key": "6"},
    {"id": "slot-7", "name": "Slot 7", "text": "", "quick_key": "7"},
    {"id": "slot-8", "name": "Slot 8", "text": "", "quick_key": "8"},
    {"id": "slot-9", "name": "Slot 9", "text": "", "quick_key": "9"},
    {"id": "slot-10", "name": "Slot 10", "text": "", "quick_key": "0"}
  ],
  "shortcuts": {
    "paste": {"modifiers": ["ctrl", "shift"], "key": "V"},
    "save": {"modifiers": ["ctrl", "shift"], "key": "C"}
  },
  "settings": {
    "confirm_overwrite": true,
    "theme": "dark",
    "start_on_login": false
  }
}
```

- `version` must be `1`. `slots` must contain at least one slot. Give each slot a unique, nonempty `id` and a nonempty `name`. Keep IDs stable when renaming or reordering. `text` may be empty. Each `quick_key` is one ASCII letter or digit, unique without regard to letter case.
- Each shortcut has one or more `modifiers` in the order `ctrl`, `alt`, `shift`, `meta`, without repeats, and one symbolic `key`. Paste and save chords must differ. Windows accepts letters, digits, F1–F24 except F12, and names such as `Space`, `Tab`, `Enter`, `Escape`, `Backspace`, `Delete`, `Insert`, `Home`, `End`, `PageUp`, `PageDown`, `Up`, `Down`, `Left`, and `Right`. Windows may reject a chord already reserved by another application. Choose another in Settings if registration fails.
- `confirm_overwrite` controls confirmation when replacing a populated slot through selected-text saving. Choose Dark, Light or System in Preferences. New installations default to Dark. System follows the operating system appearance. The theme changes after a successful settings save. `start_on_login` is a preference; the Windows registration determines the displayed startup state.

The loader rejects malformed JSON, missing or unknown fields, duplicate fields, unsupported versions, duplicate IDs or quick keys, and conflicting shortcuts. If loading fails, PasteSlot keeps the invalid file for recovery and uses defaults for that session. Settings writes are disabled until you repair the file and restart. With the app closed, restore your backup or fix the reported problem, then restart. Keep a backup before deleting an invalid file to start fresh.

## Privacy, permissions and limitations

The JSON contains **plain text and is not encrypted**. Anyone with access to the file or its backups can read the slots. The warning in the slot editor and save picker advises against storing passwords, API keys, tokens, or other confidential information. It does not scan or block text. PasteSlot requests restrictive directory permissions where supported. Windows access is governed by filesystem permissions and inherited access controls. Settings and Start on Login use the current user's profile and registry access. Protect your user profile and backups.

PasteSlot does not collect clipboard history, poll the clipboard, use an account or backend, send telemetry, or make network requests. It does not log slot or clipboard text. On Windows, short single-line slots type directly and leave the clipboard untouched. Long or multiline slots and slots containing tabs use clipboard paste. PasteSlot preserves empty and standard text clipboards when ownership and sequence checks succeed. It stops and explains the problem if it cannot preserve the current formats. Windows can block input to elevated applications, and some targets handle simulated input differently. Check the destination before retrying partial input.

In the acceptance build, unsupported clipboard formats require one-time consent before requesting a copy. Cancel leaves the clipboard and slots unchanged. Continuing can replace the clipboard without restoring it, and still requires a fresh copy from the target. Native save, paste, clipboard and tray acceptance remains incomplete; see [the task list](TASKS.md) for evidence and limits.

Start on Login uses the current user’s Windows `Run` registry entry. Windows may delay launch after sign-in. If the executable moves, the entry can point to the old location. Use Settings to replace or remove the mismatched registration explicitly. Disable Start on Login and quit from the tray before moving or removing the app. Removing the application leaves the configuration file in place.
