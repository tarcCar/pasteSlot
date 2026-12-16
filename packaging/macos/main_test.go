package main

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBundle(t *testing.T) {
	var p struct {
		XMLName xml.Name `xml:"plist"`
		Dict    struct {
			Keys    []string  `xml:"key"`
			Strings []string  `xml:"string"`
			True    *struct{} `xml:"true"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal([]byte(plist("1.2.3")), &p); err != nil {
		t.Fatal(err)
	}
	if p.Dict.True == nil || !strings.Contains(strings.Join(p.Dict.Strings, ","), bundleID) {
		t.Fatal("invalid metadata")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "input")
	out := filepath.Join(dir, "PasteSlot.app")
	if err := os.WriteFile(src, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := assemble(src, out, "1.2.3"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(out, "Contents", "MacOS", "pasteslot"))
	if err != nil || string(data) != "synthetic" {
		t.Fatal("bad executable")
	}
	if err := assemble(src, out, "1.2.3"); err == nil {
		t.Fatal("overwrote bundle")
	}
	if err := assemble(src, filepath.Join(dir, "Bad.app"), "../bad"); err == nil {
		t.Fatal("accepted invalid version")
	}
}
