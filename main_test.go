package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/opt"
)

func TestDJB2MatchesCodexSDKKey(t *testing.T) {
	got := djb2("k:" + sdkKey)
	want := "685440364" // Observed live in Codex Local Storage: statsig.stable_id.685440364
	if got != want {
		t.Fatalf("djb2(\"k:\"+sdkKey) = %s, want %s", got, want)
	}
}

func TestPatchFreshLevelDB(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "leveldb")
	db, err := leveldb.OpenFile(dir, nil)
	if err != nil {
		t.Fatalf("create db: %v", err)
	}
	_ = db.Close()

	if err := patchLevelDB(dir, false); err != nil {
		t.Fatalf("patchLevelDB failed: %v", err)
	}

	db, err = leveldb.OpenFile(dir, &opt.Options{ReadOnly: true})
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer db.Close()

	// Verify stable_id created
	stableRaw, err := db.Get([]byte(originPrefix+"statsig.stable_id.685440364"), nil)
	if err != nil {
		t.Fatalf("missing stable_id: %v", err)
	}
	var stableID string
	if err := json.Unmarshal([]byte(decodeChromiumVal(stableRaw)), &stableID); err != nil || stableID == "" {
		t.Fatalf("invalid stable_id: %q (%v)", decodeChromiumVal(stableRaw), err)
	}

	// Verify API key mode evaluation entry
	apiKeyHash := storageKey(sdkKey, "ua-"+stableID, map[string]string{
		"stableID":                 stableID,
		"source_surface_stable_id": stableID,
	})
	evalRaw, err := db.Get([]byte(originPrefix+"statsig.cached.evaluations."+apiKeyHash), nil)
	if err != nil {
		t.Fatalf("missing api key evaluation cache: %v", err)
	}
	var outer map[string]any
	if err := json.Unmarshal([]byte(decodeChromiumVal(evalRaw)), &outer); err != nil {
		t.Fatalf("unmarshal outer: %v", err)
	}
	var inner map[string]any
	if err := json.Unmarshal([]byte(outer["data"].(string)), &inner); err != nil {
		t.Fatalf("unmarshal inner: %v", err)
	}
	layers := inner["layer_configs"].(map[string]any)
	l72 := layers[i18nLayerID].(map[string]any)
	val := l72["value"].(map[string]any)
	if val["enable_i18n"] != true {
		t.Fatalf("expected enable_i18n=true, got %v", val["enable_i18n"])
	}
	if _, ok := layers[djb2(i18nLayerID)]; !ok {
		t.Fatalf("expected hashed layer key %s to exist", djb2(i18nLayerID))
	}

	// Verify last_modified_time updated
	lmtRaw, err := db.Get([]byte(originPrefix+"statsig.last_modified_time.evaluations"), nil)
	if err != nil {
		t.Fatalf("missing last_modified_time: %v", err)
	}
	var lmt map[string]int64
	if err := json.Unmarshal([]byte(decodeChromiumVal(lmtRaw)), &lmt); err != nil {
		t.Fatalf("unmarshal lmt: %v", err)
	}
	if lmt["statsig.cached.evaluations."+apiKeyHash] <= 0 {
		t.Fatalf("expected positive timestamp in lmt for api key hash")
	}

	// Ensure no leftover files
	_ = os.RemoveAll(dir)
}
