package persistence

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"pasteslot/internal/config"
)

func restartFixture() config.Config {
	cfg := config.Defaults()
	cfg.Slots[0].Text = "Synthetic first line\n第二行 — café"
	cfg.Slots[1].Name = "Synthetic second slot"
	return cfg
}

// The helper runs in a separate process so restart and abrupt exit exercise
// real filesystem behavior without touching the user's configuration.
func TestPersistenceProcessHelper(t *testing.T) {
	mode := os.Getenv("PASTESLOT_TEST_PERSISTENCE_MODE")
	if mode == "" {
		return
	}
	path := filepath.Join(os.Getenv("PASTESLOT_TEST_PERSISTENCE_DIR"), "config.json")
	switch mode {
	case "write":
		if err := SaveConfig(path, restartFixture()); err != nil {
			t.Fatal("helper save failed")
		}
	case "read":
		got, firstRun, err := LoadConfig(path)
		if err != nil || firstRun || !reflect.DeepEqual(got, restartFixture()) {
			t.Fatal("helper could not load the expected configuration")
		}
	case "interrupt":
		_ = saveConfig(path, config.Defaults(), interruptedSaveOps{})
		t.Fatal("interrupted save unexpectedly returned")
	default:
		t.Fatal("unknown helper mode")
	}
}

type interruptedSaveOps struct{ osSaveOps }

func (ops interruptedSaveOps) CreateTemp(dir, pattern string) (saveFile, error) {
	file, err := ops.osSaveOps.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	return interruptedSaveFile{file}, nil
}

type interruptedSaveFile struct{ saveFile }

func (file interruptedSaveFile) Write(data []byte) (int, error) {
	if len(data) < 2 {
		os.Exit(74)
	}
	if _, err := file.saveFile.Write(data[:len(data)/2]); err != nil {
		os.Exit(74)
	}
	if err := file.Sync(); err != nil {
		os.Exit(74)
	}
	// Deliberately skip deferred cleanup, as an interrupted process would.
	os.Exit(73)
	return 0, nil
}

func runPersistenceHelper(t *testing.T, dir, mode string, wantExit int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestPersistenceProcessHelper$")
	cmd.Env = append(os.Environ(), "PASTESLOT_TEST_PERSISTENCE_MODE="+mode, "PASTESLOT_TEST_PERSISTENCE_DIR="+dir)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatal("persistence helper timed out")
	}
	exit := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatal("could not run persistence helper")
		}
		exit = exitErr.ExitCode()
	}
	if exit != wantExit {
		t.Fatalf("persistence helper %s exited %d, want %d", mode, exit, wantExit)
	}
	if bytes.Contains(output, []byte(restartFixture().Slots[0].Text)) {
		t.Fatal("helper diagnostics contained slot text")
	}
}

func TestPersistenceAcrossProcessesAndInterruptedWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	runPersistenceHelper(t, dir, "write", 0)
	runPersistenceHelper(t, dir, "read", 0)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	runPersistenceHelper(t, dir, "interrupt", 73)
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("interrupted write changed the destination")
	}
	temps, err := filepath.Glob(filepath.Join(dir, ".pasteslot-config-*.tmp"))
	if err != nil || len(temps) != 1 {
		t.Fatal("expected one abandoned temporary file after interruption")
	}
	info, err := os.Stat(temps[0])
	if err != nil || info.Size() == 0 {
		t.Fatal("interruption did not leave a partial temporary write")
	}
	runPersistenceHelper(t, dir, "read", 0)
}

func TestCorruptFileRecoveryPreservesActiveConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	want := restartFixture()
	if err := SaveConfig(path, want); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := []byte("{\"version\":1,\"text\":\"synthetic-corrupt-marker\"")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	current := restartFixture()
	firstRun, err := ReloadConfig(path, &current)
	if err == nil || firstRun || strings.Contains(err.Error(), "synthetic-corrupt-marker") || !reflect.DeepEqual(current, want) {
		t.Fatal("invalid reload did not preserve the active configuration and safe diagnostics")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, corrupt) {
		t.Fatal("invalid source was modified")
	}
	if err := os.WriteFile(path, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	current = config.Defaults()
	firstRun, err = ReloadConfig(path, &current)
	if err != nil || firstRun || !reflect.DeepEqual(current, want) {
		t.Fatal("restored valid file did not reload")
	}
}

type limitedWriter struct {
	limit int
	data  bytes.Buffer
}

func (w *limitedWriter) Write(data []byte) (int, error) {
	if len(data) > w.limit {
		data = data[:w.limit]
	}
	return w.data.Write(data)
}

func TestWriteAllHandlesShortAndZeroProgress(t *testing.T) {
	payload := []byte("synthetic")
	short := &limitedWriter{limit: 2}
	if err := writeAll(short, payload); err != nil || !bytes.Equal(short.data.Bytes(), payload) {
		t.Fatal("short writes did not complete")
	}
	if err := writeAll(&limitedWriter{}, payload); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero-progress write error = %v, want short write", err)
	}
}
