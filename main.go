package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
	"github.com/syndtr/goleveldb/leveldb/storage"
)

const (
	originPrefix = "_app://-\x00\x01"
	sdkKey       = "client-sYWqzCYMRkUg4DqqiZcR5DGTNl2iD7zNJY0HoeDLzxR"
	i18nLayerID  = "72216192"
)

func djb2(s string) string {
	var h int32 = 0
	for _, r := range s {
		h = (h << 5) - h + r
	}
	return fmt.Sprintf("%d", uint32(h))
}

func storageKey(sdk, userID string, customIDs map[string]string) string {
	keys := make([]string, 0, len(customIDs))
	for k := range customIDs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	cidParts := make([]string, 0, len(keys))
	for _, k := range keys {
		cidParts = append(cidParts, fmt.Sprintf("%s-%s", k, customIDs[k]))
	}
	raw := fmt.Sprintf("uid:%s|cids:%s|k:%s", userID, strings.Join(cidParts, ","), sdk)
	return djb2(raw)
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func encodeChromiumVal(s string) []byte {
	// Chromium Local Storage uses 0x01 prefix for Latin-1/ASCII strings.
	out := make([]byte, 1+len(s))
	out[0] = 0x01
	copy(out[1:], s)
	return out
}

func decodeChromiumVal(v []byte) string {
	if len(v) == 0 {
		return ""
	}
	if v[0] == 0x01 {
		return string(v[1:])
	}
	if v[0] == 0x00 && len(v) > 1 {
		b := v[1:]
		u16 := make([]uint16, len(b)/2)
		for i := 0; i < len(u16); i++ {
			u16[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		return string(utf16.Decode(u16))
	}
	return string(v)
}

func findCodexLevelDBPaths() []string {
	var found []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" {
			return
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		if seen[abs] {
			return
		}
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			seen[abs] = true
			found = append(found, abs)
		}
	}

	if runtime.GOOS == "windows" {
		localAppData := os.Getenv("LOCALAPPDATA")
		appData := os.Getenv("APPDATA")
		if localAppData != "" {
			matches, _ := filepath.Glob(filepath.Join(localAppData, "Packages", "OpenAI.Codex_*"))
			for _, m := range matches {
				add(filepath.Join(m, "LocalCache", "Roaming", "Codex", "web", "Codex", "Default", "Local Storage", "leveldb"))
				add(filepath.Join(m, "LocalCache", "Roaming", "Codex", "Local Storage", "leveldb"))
			}
		}
		if appData != "" {
			add(filepath.Join(appData, "Codex", "web", "Codex", "Default", "Local Storage", "leveldb"))
			add(filepath.Join(appData, "Codex", "Local Storage", "leveldb"))
		}
	} else if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		if home != "" {
			add(filepath.Join(home, "Library", "Application Support", "Codex", "Local Storage", "leveldb"))
			add(filepath.Join(home, "Library", "Application Support", "Codex", "web", "Codex", "Default", "Local Storage", "leveldb"))
		}
	} else {
		home, _ := os.UserHomeDir()
		if home != "" {
			add(filepath.Join(home, ".config", "Codex", "Local Storage", "leveldb"))
		}
	}
	return found
}

type chatgptAuthInfo struct {
	UserID    string
	AccountID string
}

func readChatGPTAuthFromCodexHome() *chatgptAuthInfo {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	authPath := filepath.Join(home, ".codex", "auth.json")
	raw, err := os.ReadFile(authPath)
	if err != nil {
		return nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	tokens, ok := doc["tokens"].(map[string]any)
	if !ok {
		return nil
	}
	info := &chatgptAuthInfo{}
	if acc, ok := tokens["account_id"].(string); ok {
		info.AccountID = acc
	}
	for _, field := range []string{"id_token", "access_token"} {
		tok, ok := tokens[field].(string)
		if !ok || tok == "" {
			continue
		}
		parts := strings.Split(tok, ".")
		if len(parts) < 2 {
			continue
		}
		payload, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil {
			continue
		}
		var claims map[string]any
		if err := json.Unmarshal(payload, &claims); err != nil {
			continue
		}
		if authClaim, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
			if uid, ok := authClaim["chatgpt_user_id"].(string); ok && uid != "" && info.UserID == "" {
				info.UserID = uid
			}
			if acc, ok := authClaim["chatgpt_account_id"].(string); ok && acc != "" && info.AccountID == "" {
				info.AccountID = acc
			}
		}
	}
	if info.UserID == "" && info.AccountID == "" {
		return nil
	}
	return info
}

func backupDir(src string) (string, error) {
	dst := fmt.Sprintf("%s.bak.%s", src, time.Now().Format("20060102-150405"))
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == "LOCK" {
			continue
		}
		in, err := os.Open(filepath.Join(src, e.Name()))
		if err != nil {
			return "", err
		}
		out, err := os.Create(filepath.Join(dst, e.Name()))
		if err != nil {
			in.Close()
			return "", err
		}
		_, copyErr := io.Copy(out, in)
		in.Close()
		out.Close()
		if copyErr != nil {
			return "", copyErr
		}
	}
	return dst, nil
}

func makeLayerEntry(name string) map[string]any {
	return map[string]any{
		"name": name,
		"value": map[string]any{
			"enable_i18n":   true,
			"locale_source": "SYSTEM",
		},
		"group":                           "offline-zh",
		"rule_id":                         "offline-zh",
		"is_device_based":                 false,
		"secondary_exposures":             []any{},
		"undelegated_secondary_exposures": []any{},
	}
}

func buildOrPatchEvaluationValue(existingRaw string, stableID string, nowMs int64) (string, error) {
	var outer map[string]any
	var inner map[string]any

	if existingRaw != "" {
		if err := json.Unmarshal([]byte(existingRaw), &outer); err == nil {
			if dataStr, ok := outer["data"].(string); ok && dataStr != "" {
				_ = json.Unmarshal([]byte(dataStr), &inner)
			}
		}
	}
	if outer == nil {
		outer = map[string]any{}
	}
	if inner == nil {
		inner = map[string]any{
			"feature_gates":   map[string]any{},
			"dynamic_configs": map[string]any{},
			"layer_configs":   map[string]any{},
			"sdkParams":       map[string]any{},
			"has_updates":     true,
			"generator":       "codex-offline-zh",
			"time":            nowMs,
			"hash_used":       "djb2",
		}
	}

	layers, ok := inner["layer_configs"].(map[string]any)
	if !ok || layers == nil {
		layers = map[string]any{}
		inner["layer_configs"] = layers
	}
	// Put both raw ID and DJB2-hashed ID so it matches regardless of hash_used mode.
	hashedLayerID := djb2(i18nLayerID)
	layers[i18nLayerID] = makeLayerEntry(i18nLayerID)
	layers[hashedLayerID] = makeLayerEntry(hashedLayerID)
	inner["has_updates"] = true
	inner["time"] = nowMs

	innerBytes, err := json.Marshal(inner)
	if err != nil {
		return "", err
	}

	outer["source"] = "Network"
	outer["data"] = string(innerBytes)
	outer["receivedAt"] = nowMs
	if stableID != "" {
		outer["stableID"] = stableID
	} else {
		outer["stableID"] = nil
	}
	if _, exists := outer["fullUserHash"]; !exists {
		outer["fullUserHash"] = nil
	}

	outerBytes, err := json.Marshal(outer)
	if err != nil {
		return "", err
	}
	return string(outerBytes), nil
}

// Keep the same exclusive lock from backup through the last write.
func openCache(path string, timeout time.Duration) (storage.Storage, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		store, err := storage.OpenFile(path, false)
		if err == nil || !lockBusy(err) || !time.Now().Before(deadline) {
			return store, err
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func patchLevelDB(dbPath string, doBackup bool) error {
	store, err := openCache(dbPath, 10*time.Second)
	if err != nil {
		return fmt.Errorf("无法打开 Codex 缓存数据库，请检查占用或权限：%w", err)
	}
	defer store.Close()
	if doBackup {
		bak, err := backupDir(dbPath)
		if err != nil {
			return fmt.Errorf("备份失败: %w", err)
		}
		fmt.Printf("[信息] 已备份原缓存目录到: %s\n", bak)
	}

	db, err := leveldb.Open(store, nil)
	if err != nil {
		return fmt.Errorf("无法打开 Codex 缓存数据库（请先彻底退出 Codex 客户端，包括右下角托盘图标）: %w", err)
	}
	defer db.Close()

	sdkHash := djb2("k:" + sdkKey)
	stableKey := originPrefix + "statsig.stable_id." + sdkHash

	var stableID string
	if rawVal, err := db.Get([]byte(stableKey), nil); err == nil {
		valStr := decodeChromiumVal(rawVal)
		_ = json.Unmarshal([]byte(valStr), &stableID)
	}
	if stableID == "" {
		stableID = newUUIDv4()
		jsonStr, _ := json.Marshal(stableID)
		if err := db.Put([]byte(stableKey), encodeChromiumVal(string(jsonStr)), nil); err != nil {
			return fmt.Errorf("写入 stable_id 失败: %w", err)
		}
		fmt.Printf("[信息] 未检测到旧 stable_id，已生成新的 stable_id: %s\n", stableID)
	} else {
		fmt.Printf("[信息] 读取到现有 stable_id: %s\n", stableID)
	}

	// Collect all target Statsig evaluation cache keys.
	targetKeys := map[string]string{} // full localStorage key (without originPrefix) -> description
	addTarget := func(hash, desc string) {
		k := "statsig.cached.evaluations." + hash
		if _, ok := targetKeys[k]; !ok {
			targetKeys[k] = desc
		}
	}

	baseCIDs := map[string]string{
		"stableID":                 stableID,
		"source_surface_stable_id": stableID,
	}
	// 1. Unauthenticated (before login)
	addTarget(storageKey(sdkKey, "", baseCIDs), "未登录状态")
	// 2. API Key mode (domestic relay / offline custom base_url)
	addTarget(storageKey(sdkKey, "ua-"+stableID, baseCIDs), "API Key 模式")

	// 3. ChatGPT account mode (if ~/.codex/auth.json exists)
	if auth := readChatGPTAuthFromCodexHome(); auth != nil {
		cids := map[string]string{
			"stableID":                 stableID,
			"source_surface_stable_id": stableID,
		}
		if auth.AccountID != "" {
			cids["account_id"] = auth.AccountID
		}
		addTarget(storageKey(sdkKey, auth.UserID, cids), "ChatGPT 个人账号模式")
		if auth.AccountID != "" {
			cidsWs := map[string]string{
				"stableID":                 stableID,
				"source_surface_stable_id": stableID,
				"account_id":               auth.AccountID,
				"workspace_id":             auth.AccountID,
			}
			addTarget(storageKey(sdkKey, auth.UserID, cidsWs), "ChatGPT 工作区账号模式")
		}
	}

	// 4. Existing keys in statsig.last_modified_time.evaluations & LevelDB
	lmtKey := originPrefix + "statsig.last_modified_time.evaluations"
	lmtMap := map[string]int64{}
	if rawLmt, err := db.Get([]byte(lmtKey), nil); err == nil {
		_ = json.Unmarshal([]byte(decodeChromiumVal(rawLmt)), &lmtMap)
		for k := range lmtMap {
			if strings.HasPrefix(k, "statsig.cached.evaluations.") {
				if _, ok := targetKeys[k]; !ok {
					targetKeys[k] = "现有缓存记录"
				}
			}
		}
	}

	iter := db.NewIterator(nil, nil)
	evalPrefix := originPrefix + "statsig.cached.evaluations."
	for iter.Next() {
		k := string(iter.Key())
		if strings.HasPrefix(k, evalPrefix) {
			shortKey := strings.TrimPrefix(k, originPrefix)
			if _, ok := targetKeys[shortKey]; !ok {
				targetKeys[shortKey] = "已有本地缓存"
			}
		}
	}
	iter.Release()

	nowMs := time.Now().UnixMilli()
	sortedKeys := make([]string, 0, len(targetKeys))
	for k := range targetKeys {
		sortedKeys = append(sortedKeys, k)
	}
	sort.Strings(sortedKeys)

	for _, shortKey := range sortedKeys {
		fullKey := originPrefix + shortKey
		var existing string
		if raw, err := db.Get([]byte(fullKey), nil); err == nil {
			existing = decodeChromiumVal(raw)
		}
		patched, err := buildOrPatchEvaluationValue(existing, stableID, nowMs)
		if err != nil {
			return fmt.Errorf("构造缓存数据失败 (%s): %w", shortKey, err)
		}
		if err := db.Put([]byte(fullKey), encodeChromiumVal(patched), nil); err != nil {
			return fmt.Errorf("写入 %s 失败: %w", shortKey, err)
		}
		lmtMap[shortKey] = nowMs
		fmt.Printf("[成功] 已写入离线中文开关: %s (%s)\n", shortKey, targetKeys[shortKey])
	}

	lmtBytes, err := json.Marshal(lmtMap)
	if err != nil {
		return err
	}
	if err := db.Put([]byte(lmtKey), encodeChromiumVal(string(lmtBytes)), nil); err != nil {
		return fmt.Errorf("更新 last_modified_time 失败: %w", err)
	}

	return nil
}

func waitBeforeExit(noPause bool) {
	if noPause {
		return
	}
	fmt.Print("\n按回车键退出...")
	var buf [1]byte
	_, _ = os.Stdin.Read(buf[:])
}

func main() {
	dbFlag := flag.String("db", "", "手动指定 Codex Local Storage 的 leveldb 目录路径")
	noBackup := flag.Bool("no-backup", false, "跳过写入前备份")
	manual := flag.Bool("manual", false, "手动关闭和启动 Codex，跳过进程检测")
	noPause := flag.Bool("no-pause", false, "执行完毕后不等待回车直接退出")
	flag.Parse()

	fmt.Println("==========================================")
	fmt.Println("   Codex 离线中文激活工具 (codex-offline-zh)")
	fmt.Println("==========================================")
	fmt.Println("说明：Codex 安装包已自带中文语言包，本工具仅在本地写入")
	fmt.Println("      i18n 开关缓存，不修改安装文件，无需访问外网。")
	fmt.Println()

	var targets []string
	reader := bufio.NewReader(os.Stdin)
	var app *desktop
	switch {
	case *dbFlag != "":
		targets = []string{*dbFlag}
	case runtime.GOOS == "windows" && !*manual && !*noPause:
		var err error
		targets, app, err = prepareWindows(reader, detectDesktop, readyCaches, 60*time.Second)
		if err != nil {
			fmt.Println("[提示]", err)
			waitBeforeExit(*noPause)
			os.Exit(1)
		}
	default:
		targets = findCodexLevelDBPaths()
	}
	if len(targets) == 0 {
		fmt.Println("[错误] 未自动找到 Codex 的 Local Storage 目录。")
		fmt.Println("请先安装并启动一次 Codex 再完全退出，或使用 --db 参数手动指定 leveldb 路径。")
		waitBeforeExit(*noPause)
		os.Exit(1)
	}
	if err := activate(targets, app, reader, func(path string) error { return patchLevelDB(path, !*noBackup) }); err != nil {
		fmt.Println("[提示]", err)
		waitBeforeExit(*noPause)
		os.Exit(1)
	}
	fmt.Println("激活完成！如果界面仍为英文，请在 Settings → Language 中选择「简体中文」。")
	if app == nil {
		fmt.Println("请打开或重新启动 Codex。")
	}
	waitBeforeExit(*noPause)
}
