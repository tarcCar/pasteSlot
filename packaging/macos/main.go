package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const bundleID = "io.github.tarccar.pasteslot"

var versionPattern = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func plist(version string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleName</key><string>PasteSlot</string>
<key>CFBundleExecutable</key><string>pasteslot</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>CFBundleShortVersionString</key><string>%s</string>
<key>CFBundleVersion</key><string>%s</string>
<key>LSMinimumSystemVersion</key><string>13.0</string>
<key>LSUIElement</key><true/>
</dict></plist>
`, bundleID, version, version)
}

func assemble(executable, output, version string) error {
	if !versionPattern.MatchString(version) {
		return fmt.Errorf("version must have three numeric components")
	}
	if executable == "" || output == "" || filepath.Ext(output) != ".app" {
		return fmt.Errorf("executable and new .app output are required")
	}
	src, err := os.Open(executable)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("input must be a regular file")
	}
	if err := os.Mkdir(output, 0755); err != nil {
		return fmt.Errorf("create new bundle: %w", err)
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(output)
		}
	}()
	contents := filepath.Join(output, "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0755); err != nil {
		return err
	}
	dst, err := os.OpenFile(filepath.Join(contents, "MacOS", "pasteslot"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist(version)), 0644); err != nil {
		return err
	}
	success = true
	return nil
}

func main() {
	executable := flag.String("executable", "", "Darwin executable")
	output := flag.String("output", "", "new .app path")
	version := flag.String("version", "", "numeric version")
	flag.Parse()
	if err := assemble(*executable, *output, *version); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
