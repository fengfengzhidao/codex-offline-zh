package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type desktop struct {
	label       string
	initialized bool
	close       func(force bool) error
	restart     func() error
}

func confirm(reader *bufio.Reader, prompt string) bool {
	fmt.Print(prompt + " [y/N] ")
	line, _ := reader.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "是":
		return true
	}
	return false
}

func activate(paths []string, app *desktop, reader *bufio.Reader, patch func(string) error) error {
	if app != nil {
		if !app.initialized {
			fmt.Println("检测到 Codex 默认实例", app.label, "。退出会中断正在进行的任务，请先保存工作。")
		}
		if !app.initialized && !confirm(reader, "允许退出该实例并在汉化成功后重新启动吗？") {
			return fmt.Errorf("已取消，未修改缓存")
		}
		if err := app.close(false); err != nil {
			fmt.Println("未能正常退出：", err)
			if !confirm(reader, "强制结束该实例可能丢失未保存的内容，是否继续？") {
				return fmt.Errorf("已取消，请检查系统托盘，未修改缓存")
			}
			if err := app.close(true); err != nil {
				return fmt.Errorf("关闭失败，请手动退出后重试：%w", err)
			}
		}
		fmt.Println("等待 Codex 释放缓存数据库…")
	}
	failed := 0
	for _, p := range paths {
		fmt.Println("[目标]", p)
		if err := patch(p); err != nil {
			failed++
			fmt.Println("[失败]", err)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d 个目录中有 %d 个激活失败，请检查上述提示，重试前请彻底退出 Codex", len(paths), failed)
	}
	if app != nil {
		if err := app.restart(); err != nil {
			return fmt.Errorf("汉化已写入，自动启动失败，请手动打开 Codex：%w", err)
		}
		fmt.Println("已请求重新启动 Codex。")
	}
	return nil
}

// An empty directory can appear before Chromium has created a usable database.
func readyCaches() []string {
	var paths []string
	for _, dir := range findCodexLevelDBPaths() {
		current, err := os.ReadFile(filepath.Join(dir, "CURRENT"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(current))
		if filepath.Base(name) != name || !strings.HasPrefix(name, "MANIFEST-") {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			paths = append(paths, dir)
		}
	}
	return paths
}

func prepareWindows(reader *bufio.Reader, detect func() (*desktop, error), caches func() []string, timeout time.Duration) ([]string, *desktop, error) {
	app, err := detect()
	if err != nil {
		return nil, nil, fmt.Errorf("无法检测 Codex，请手动启动并退出后使用 --manual 重试：%w", err)
	}
	if app == nil {
		return nil, nil, fmt.Errorf("未检测到 Codex 桌面版，请先下载安装。若已安装在自定义位置，请手动启动并退出后使用 --manual 重试")
	}
	if paths := caches(); len(paths) > 0 {
		if app.close == nil {
			app = nil
		}
		return paths, app, nil
	}
	started := app.close == nil
	if started {
		fmt.Println("已安装 Codex，尚未找到初始化完成的缓存。")
		if !confirm(reader, "是否自动启动 Codex，初始化后关闭、汉化并重新启动？") {
			return nil, nil, fmt.Errorf("已取消，未启动 Codex")
		}
		if err := app.restart(); err != nil {
			return nil, nil, fmt.Errorf("启动失败，请手动打开 Codex 后重试：%w", err)
		}
	}
	fmt.Printf("正在等待 Codex 初始化缓存（最多 %.0f 秒），请暂时不要开始新任务。\n", timeout.Seconds())
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if paths := caches(); len(paths) > 0 {
			running, err := detect()
			if err != nil {
				return nil, nil, fmt.Errorf("无法确认运行中的 Codex，请手动退出后重试：%w", err)
			}
			if running != nil && running.close != nil {
				running.initialized = started
				return paths, running, nil
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return nil, nil, fmt.Errorf("等待初始化超时，未执行汉化。请确认 Codex 已正常打开，完成首次启动后重试")
}
