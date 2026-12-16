PasteSlot for Windows x64

THIRD_PARTY_NOTICES.txt contains the licenses for the bundled dependencies.

Install
1. Extract the ZIP to a folder you own, such as %LOCALAPPDATA%\Programs\PasteSlot.
2. Run pasteslot.exe from that folder. Use the tray icon to open Settings or quit.
3. Edit slot text in Settings and save. The default paste shortcut is Ctrl+Shift+V.

Remove or move
1. If Start on Login is enabled, turn it off in PasteSlot first. Windows may
   retain the old executable path if you move or delete the application.
2. Quit PasteSlot from its tray menu, then delete or move the application folder.
3. Your configuration remains in %APPDATA%\PasteSlot\config.json. Back it up
   before deleting it if you also want to remove your slots and settings.

The JSON file contains plain text and is not encrypted. Start on Login uses
the current user's Windows Run entry. Windows may delay launch after sign-in.
The normal build keeps selected-text saving disabled pending native acceptance.
Native paste and other Windows acceptance checks remain incomplete. See the
project's docs/SPEC.md and docs/TASKS.md for recorded limitations.
