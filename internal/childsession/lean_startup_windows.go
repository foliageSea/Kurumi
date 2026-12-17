//go:build windows

package childsession

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	startupRunKey      = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupApprovedKey = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\`
	startupJournal     = "lean-startup.json"
)

// StartupItem identifies an explicitly selectable current-user startup entry.
type StartupItem struct {
	ID    string
	Name  string
	Group string
}

func startupItem(id string) (StartupItem, bool) {
	group, name, ok := strings.Cut(id, "/")
	if !ok || name == "" || strings.ContainsAny(name, "\x00\r\n") || strings.EqualFold(name, "KurumiInputAgent") {
		return StartupItem{}, false
	}
	if group != "Run" && group != "StartupFolder" {
		return StartupItem{}, false
	}
	return StartupItem{id, name, group}, true
}

// ListStartupItems lists HKCU Run and per-user Startup folder entries; it never writes.
func ListStartupItems() ([]StartupItem, error) {
	var items []StartupItem
	add := func(group, name string) {
		if item, ok := startupItem(group + "/" + name); ok {
			items = append(items, item)
		}
	}
	var errs []error
	key, err := registry.OpenKey(registry.CURRENT_USER, startupRunKey, registry.QUERY_VALUE)
	if err == nil {
		names, listErr := key.ReadValueNames(-1)
		_ = key.Close()
		errs = append(errs, listErr)
		for _, name := range names {
			add("Run", name)
		}
	} else if !errors.Is(err, registry.ErrNotExist) {
		errs = append(errs, err)
	}
	folder, err := windows.KnownFolderPath(windows.FOLDERID_Startup, windows.KF_FLAG_DONT_VERIFY)
	if err == nil {
		var files []os.DirEntry
		files, err = os.ReadDir(folder)
		for _, file := range files {
			if !file.IsDir() && !strings.EqualFold(file.Name(), "desktop.ini") {
				add("StartupFolder", file.Name())
			}
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	slices.SortFunc(items, func(a, b StartupItem) int {
		return strings.Compare(strings.ToLower(a.ID), strings.ToLower(b.ID))
	})
	return items, errors.Join(errs...)
}

type startupStore interface {
	read(StartupItem) ([]byte, error) // nil means no approval value exists
	write(StartupItem, []byte) error  // nil deletes the value
}

type registryStartupStore struct{}

func (registryStartupStore) read(item StartupItem) ([]byte, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, startupApprovedKey+item.Group, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer key.Close()
	data, _, err := key.GetBinaryValue(item.Name)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func (registryStartupStore) write(item StartupItem, data []byte) error {
	if data == nil {
		key, err := registry.OpenKey(registry.CURRENT_USER, startupApprovedKey+item.Group, registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer key.Close()
		err = key.DeleteValue(item.Name)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, startupApprovedKey+item.Group, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetBinaryValue(item.Name, data)
}

type startupChange struct {
	ID     string `json:"id"`
	Before []byte `json:"before"`
	Marker []byte `json:"marker"`
}

// LeanStartup holds the per-profile journal lock until Restore. A process crash
// releases the lock; the next launch compares and restores any journaled values.
type LeanStartup struct {
	lock    *os.File
	journal string
	store   startupStore
	Count   int
}

func openLeanStartup(dir string, store startupStore) (*LeanStartup, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lean-startup.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_FAIL_IMMEDIATELY|windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); err != nil {
		_ = f.Close()
		return nil, err
	}
	return &LeanStartup{lock: f, journal: filepath.Join(dir, startupJournal), store: store}, nil
}

// RecoverLeanStartup recovers an interrupted launch even if the feature is now off.
func RecoverLeanStartup(dir string) (bool, error) {
	if _, err := os.Stat(filepath.Join(dir, startupJournal)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	g, err := openLeanStartup(dir, registryStartupStore{})
	if err != nil {
		return false, err
	}
	recovered, err := g.restoreJournal()
	return recovered, errors.Join(err, g.lock.Close())
}

// BeginLeanStartup only touches selected items still present in the source list.
func BeginLeanStartup(dir, selection string) (*LeanStartup, error) {
	items, err := ListStartupItems()
	if err != nil {
		return nil, err
	}
	return beginLeanStartup(dir, selection, items, registryStartupStore{})
}

func beginLeanStartup(dir, selection string, items []StartupItem, store startupStore) (*LeanStartup, error) {
	g, err := openLeanStartup(dir, store)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*LeanStartup, error) {
		return nil, errors.Join(err, g.lock.Close())
	}
	if _, err := g.restoreJournal(); err != nil {
		return fail(err)
	}
	chosen := make(map[string]bool)
	for id := range strings.SplitSeq(selection, "\n") {
		chosen[strings.ToLower(id)] = true
	}
	var changes []startupChange
	marker := make([]byte, 12)
	marker[0] = 3 // disabled, followed by the Windows FILETIME of this change
	ft := windows.NsecToFiletime(time.Now().UnixNano())
	binary.LittleEndian.PutUint32(marker[4:], ft.LowDateTime)
	binary.LittleEndian.PutUint32(marker[8:], ft.HighDateTime)
	for _, candidate := range items {
		item, ok := startupItem(candidate.ID)
		if !ok || !chosen[strings.ToLower(item.ID)] {
			continue
		}
		before, err := store.read(item)
		if errors.Is(err, registry.ErrUnexpectedType) {
			continue
		}
		if err != nil {
			return fail(fmt.Errorf("%s: %w", item.Name, err))
		}
		if before != nil && !enabledStartupApproval(before) {
			continue
		}
		changes = append(changes, startupChange{item.ID, before, marker})
	}
	if len(changes) == 0 {
		return nil, g.lock.Close()
	}
	if err := g.writeJournal(changes); err != nil {
		return fail(err)
	}
	for _, change := range changes {
		item, _ := startupItem(change.ID)
		current, err := store.read(item)
		if errors.Is(err, registry.ErrUnexpectedType) || err == nil && !bytes.Equal(current, change.Before) {
			continue
		}
		if err == nil {
			err = store.write(item, change.Marker)
		}
		if err != nil {
			return nil, errors.Join(fmt.Errorf("%s: %w", item.Name, err), g.Restore())
		}
		g.Count++
	}
	if g.Count == 0 {
		return nil, g.Restore()
	}
	return g, nil
}

func enabledStartupApproval(data []byte) bool {
	if len(data) != 12 {
		return false
	}
	state := binary.LittleEndian.Uint32(data)
	return state == 2 || state == 6
}

func (g *LeanStartup) writeJournal(changes []startupChange) error {
	f, err := os.CreateTemp(filepath.Dir(g.journal), ".lean-startup-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(changes)
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), g.journal)
}

// Restore is idempotent and must be called by the owner on the same thread.
func (g *LeanStartup) Restore() error {
	if g.lock == nil {
		return nil
	}
	_, err := g.restoreJournal()
	err = errors.Join(err, g.lock.Close())
	g.lock = nil
	return err
}

func (g *LeanStartup) restoreJournal() (bool, error) {
	data, err := os.ReadFile(g.journal)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var changes []startupChange
	if err := json.Unmarshal(data, &changes); err != nil {
		return false, err
	}
	for _, change := range changes {
		if _, ok := startupItem(change.ID); !ok || len(change.Marker) != 12 || binary.LittleEndian.Uint32(change.Marker) != 3 ||
			(change.Before != nil && !enabledStartupApproval(change.Before)) {
			return false, errors.New("精简启动恢复记录无效")
		}
	}
	var errs []error
	for _, change := range changes {
		item, _ := startupItem(change.ID)
		current, err := g.store.read(item)
		if errors.Is(err, registry.ErrUnexpectedType) {
			continue // Another writer changed the value type.
		}
		if err == nil && bytes.Equal(current, change.Marker) {
			err = g.store.write(item, change.Before)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", item.Name, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return false, err // Keep the journal for another recovery attempt.
	}
	return true, os.Remove(g.journal)
}
