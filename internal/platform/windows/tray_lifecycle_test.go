package windows

import (
	"errors"
	"testing"
)

func TestTrayIconLifecycleAddsAndDeletesOnce(t *testing.T) {
	var life trayIconLifecycle
	adds, deletes := 0, 0
	add := func() error { adds++; return nil }
	remove := func() error { deletes++; return nil }
	if err := life.add(add); err != nil {
		t.Fatal(err)
	}
	if err := life.add(add); err == nil {
		t.Fatal("second add succeeded while icon was active")
	}
	if err := life.delete(remove); err != nil {
		t.Fatal(err)
	}
	if err := life.delete(remove); err != nil {
		t.Fatal(err)
	}
	if adds != 1 || deletes != 1 {
		t.Fatalf("native add/delete calls = %d/%d, want 1/1", adds, deletes)
	}
}

func TestTrayIconLifecycleDoesNotDeleteAfterFailedAdd(t *testing.T) {
	var life trayIconLifecycle
	adds, deletes := 0, 0
	if err := life.add(func() error { adds++; return errors.New("add failed") }); err == nil {
		t.Fatal("add failure was lost")
	}
	if err := life.delete(func() error { deletes++; return nil }); err != nil {
		t.Fatal(err)
	}
	if adds != 1 || deletes != 0 {
		t.Fatalf("native add/delete calls = %d/%d, want 1/0", adds, deletes)
	}
}

func TestTrayIconLifecycleRetriesFailedDelete(t *testing.T) {
	var life trayIconLifecycle
	deletes := 0
	if err := life.add(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := life.delete(func() error { deletes++; return errors.New("delete failed") }); err == nil {
		t.Fatal("delete failure was lost")
	}
	if err := life.delete(func() error { deletes++; return nil }); err != nil {
		t.Fatal(err)
	}
	if deletes != 2 {
		t.Fatalf("native delete calls = %d, want retry", deletes)
	}
}
