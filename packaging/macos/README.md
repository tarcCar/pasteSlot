# macOS distribution

The experimental bundle uses identifier `io.github.tarccar.pasteslot` and targets
macOS 13 or newer. Confirm identifier ownership and the Developer ID team before
shipping. The repository does not yet contain a macOS product entry point.
Supply a built Darwin executable explicitly. The Windows executable is unsuitable.

From the repository root on a Mac, assemble a new unsigned development bundle

```sh
sh packaging/macos/assemble.sh -executable /path/to/darwin/pasteslot -output PasteSlot.app -version 1.0.0 -notices /path/to/THIRD_PARTY_NOTICES.txt
plutil -lint PasteSlot.app/Contents/Info.plist
```

Supply the notices for all dependencies linked into the executable. The assembler copies them into Contents/Resources.
For distribution, use a Developer ID Application certificate and hardened runtime

```sh
codesign --force --options runtime --timestamp --sign "Developer ID Application: YOUR NAME (TEAMID)" PasteSlot.app
codesign --verify --strict --verbose=2 PasteSlot.app
ditto -c -k --keepParent PasteSlot.app PasteSlot-notarization.zip
xcrun notarytool submit PasteSlot-notarization.zip --keychain-profile YOUR_PROFILE --wait
xcrun stapler staple PasteSlot.app
xcrun stapler validate PasteSlot.app
spctl --assess --type execute --verbose=2 PasteSlot.app
ditto -c -k --keepParent PasteSlot.app PasteSlot-distribution.zip
```

Configure the keychain profile outside the repository. Submission requires an
Apple developer account and sends the archive to Apple. Review the notarization
result and resolve any rejection before distributing.

Copy the signed bundle to Applications using Finder, then open it. Grant any
requested permissions explicitly in System Settings. Enable login startup only
on request and inspect Login Items if macOS requires approval. Moving the app
may require re-registering it. Disable startup before removing the bundle.
Local JSON remains in the user's application data directory and is unencrypted.
These steps require native verification before a support claim.
