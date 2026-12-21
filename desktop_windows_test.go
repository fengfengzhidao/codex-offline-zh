package main

import (
	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/storage"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLockReleaseAndBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "leveldb")
	store, err := storage.OpenFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := openCache(path, 20*time.Millisecond); !lockBusy(err) {
		t.Fatalf("expected lock contention: %v", err)
	}
	timer := time.AfterFunc(100*time.Millisecond, func() { store.Close() })
	defer timer.Stop()
	if err := patchLevelDB(path, true); err != nil {
		t.Fatal(err)
	}
	backups, _ := filepath.Glob(path + ".bak.*")
	if len(backups) != 1 {
		t.Fatalf("backups: %v", backups)
	}
}

func TestCacheInitialization(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("APPDATA", root)
	path := filepath.Join(root, "Codex", "Local Storage", "leveldb")
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if len(readyCaches()) != 0 {
		t.Fatal("empty directory accepted")
	}
	store, err := leveldb.OpenFile(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if paths := readyCaches(); len(paths) != 1 || paths[0] != path {
		t.Fatalf("live DB missing: %v", paths)
	}
}
