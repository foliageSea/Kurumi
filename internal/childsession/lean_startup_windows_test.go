//go:build windows

package childsession

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

type memoryStartupStore struct {
	values map[string][]byte
	fail   func(StartupItem, []byte) bool
}

func (s *memoryStartupStore) read(item StartupItem) ([]byte, error) {
	return s.values[item.ID], nil
}

func (s *memoryStartupStore) write(item StartupItem, value []byte) error {
	if s.fail != nil && s.fail(item, value) {
		return errors.New("simulated registry write failure")
	}
	if value == nil {
		delete(s.values, item.ID)
	} else {
		s.values[item.ID] = bytes.Clone(value)
	}
	return nil
}

func startupTestItems(ids ...string) []StartupItem {
	var items []StartupItem
	for _, id := range ids {
		items = append(items, StartupItem{ID: id})
	}
	return items
}

func TestLeanStartupSelectedItemsAndRestore(t *testing.T) {
	dir := t.TempDir()
	enabled := [12]byte{2}
	disabled := [12]byte{3, 0, 0, 0, 42}
	s := &memoryStartupStore{values: map[string][]byte{
		"Run/One": enabled[:], "Run/Other": enabled[:], "Run/Disabled": disabled[:],
		"Run/KurumiInputAgent": enabled[:], "Run/Removed": enabled[:],
	}}
	selection := "run/one\nStartupFolder/App.lnk\nRun/Disabled\nRun/KurumiInputAgent\nRun/Removed"
	items := startupTestItems("Run/One", "StartupFolder/App.lnk", "Run/Other", "Run/Disabled", "Run/KurumiInputAgent")
	g, err := beginLeanStartup(dir, selection, items, s)
	if err != nil || g == nil || g.Count != 2 {
		t.Fatalf("expected two paused entries, got %v, %v", g, err)
	}
	for _, id := range []string{"Run/One", "StartupFolder/App.lnk"} {
		if value := s.values[id]; len(value) != 12 || value[0] != 3 {
			t.Fatalf("%s was not paused: %x", id, value)
		}
	}
	for _, id := range []string{"Run/Other", "Run/KurumiInputAgent", "Run/Removed"} {
		if !bytes.Equal(s.values[id], enabled[:]) {
			t.Fatalf("unexpectedly changed %s", id)
		}
	}
	if !bytes.Equal(s.values["Run/Disabled"], disabled[:]) {
		t.Fatal("changed an already disabled entry")
	}
	if err := g.Restore(); err != nil {
		t.Fatal(err)
	}
	if err := g.Restore(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(s.values["Run/One"], enabled[:]) || s.values["StartupFolder/App.lnk"] != nil {
		t.Fatalf("did not restore original values: %v", s.values)
	}
	if _, err := os.Stat(filepath.Join(dir, startupJournal)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected journal removal, got %v", err)
	}
}

func TestLeanStartupRecoversJournalWithoutOverwritingChanges(t *testing.T) {
	dir := t.TempDir()
	s := &memoryStartupStore{values: make(map[string][]byte)}
	items := startupTestItems("Run/One", "Run/Two")
	g, err := beginLeanStartup(dir, "Run/One\nRun/Two", items, s)
	if err != nil || g == nil {
		t.Fatalf("begin = %v, %v", g, err)
	}
	if _, err := openLeanStartup(dir, s); err == nil {
		t.Fatal("another instance should not take over a live journal")
	}
	// Simulate a crash by releasing the OS lock without restoring registry values.
	if err := g.lock.Close(); err != nil {
		t.Fatal(err)
	}
	changed := [12]byte{3, 0, 0, 0, 11}
	s.values["Run/Two"] = changed[:]
	recovery, err := openLeanStartup(dir, s)
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.lock.Close()
	didRecover, err := recovery.restoreJournal()
	if err != nil || !didRecover || s.values["Run/One"] != nil || !bytes.Equal(s.values["Run/Two"], changed[:]) {
		t.Fatalf("unexpected recovery: %v, %v, %v", didRecover, err, s.values)
	}
}

func TestLeanStartupRollsBackPartialWriteAndRetainsFailedRestore(t *testing.T) {
	for _, failRestore := range []bool{false, true} {
		dir := t.TempDir()
		s := &memoryStartupStore{values: make(map[string][]byte)}
		s.fail = func(item StartupItem, data []byte) bool {
			return item.ID == "Run/Two" || (failRestore && data == nil)
		}
		if g, err := beginLeanStartup(dir, "Run/One\nRun/Two", startupTestItems("Run/One", "Run/Two"), s); g != nil || err == nil {
			t.Fatalf("expected failure and rollback, got %v, %v", g, err)
		}
		if (s.values["Run/One"] != nil) != failRestore || s.values["Run/Two"] != nil {
			t.Fatalf("unexpected rollback state, failRestore=%v: %v", failRestore, s.values)
		}
		if _, err := os.Stat(filepath.Join(dir, startupJournal)); (err == nil) != failRestore {
			t.Fatalf("unexpected journal state, failRestore=%v: %v", failRestore, err)
		}
		s.fail = nil
		recovery, err := openLeanStartup(dir, s)
		if err != nil {
			t.Fatal(err)
		}
		if err := recovery.Restore(); err != nil || len(s.values) != 0 {
			t.Fatalf("retry did not restore values: %v, %v", s.values, err)
		}
	}
}
