# Codex 离线中文激活工具 (`codex-offline-zh`)

让**无法访问外网**的用户也能离线将 OpenAI Codex 桌面端切换为简体中文界面。

## 为什么需要这个工具？

- Codex 桌面端安装包**本身已经内置了完整的中文语言包**（`zh-CN` / `zh-HK` / `zh-TW`），并不需要联网下载语言包。
- 但前端是否启用多语言受 Statsig 远程开关 `enable_i18n`（layer `72216192`，请求 `https://ab.chatgpt.com/v1`）控制，且代码里的默认值是 `false`。在没有外网代理的情况下，拿不到远程配置，界面就会一直回退成英文。
- 本工具**不修改受保护的安装包 / MSIX 文件，也不破坏数字签名**，仅在本地 Codex 的 `Local Storage`（LevelDB）缓存中写入一条 `enable_i18n: true` 的 Statsig 配置记录，重启 Codex 即可离线加载自带的中文语言包。

## 特性

- **纯离线、零依赖**：单文件可执行程序，无需外网、无需代理、无需管理员权限。
- **自动安全备份**：写入前自动将原 `leveldb` 目录备份为 `leveldb.bak.<时间戳>`。
- **全模式兼容**：自动同时覆盖**未登录状态**、**API Key / 国内中转模式**、**ChatGPT 账号模式**及已有缓存记录。
- **普通更新不失效**：写入的是用户数据目录缓存，Codex 常规版本升级不会清空。

## 下载使用

前往本仓库的 [Releases](https://github.com/fengfengzhidao/codex-offline-zh/releases) 页面下载对应平台的二进制程序：

- Windows (x64)：`codex-offline-zh-windows-amd64.exe`
- Windows (ARM64)：`codex-offline-zh-windows-arm64.exe`
- macOS (Apple Silicon)：`codex-offline-zh-darwin-arm64`
- macOS (Intel)：`codex-offline-zh-darwin-amd64`
- Linux (x64)：`codex-offline-zh-linux-amd64`

### Windows 使用步骤

1. 保存正在进行的工作，双击运行下载的 `codex-offline-zh-windows-amd64.exe`。
2. 首次安装后无需手动启动。若尚未生成缓存，输入 `y` 并回车，允许工具启动 Codex，等初始化完成后关闭、汉化并重新启动。请暂时不要开始新任务。直接回车可取消。
3. 如果检测到正在运行的 Codex 默认实例，输入 `y` 并回车允许工具关闭它。直接回车会取消本次操作。若 5 秒后仍在运行，工具会再次询问是否强制结束。强制结束可能丢失未保存的内容。
4. 工具会等待数据库解锁（每个目录最多重试 10 秒），再备份并写入。所有目录成功后，工具会请求重启刚刚关闭的默认实例。已有缓存且原先未运行时请自行打开。
5. 如果系统语言不是中文，可在 **Settings → Language** 中手动选择「简体中文」。

自动关闭仅用于 Windows 默认实例，跳过带 `--user-data-dir` 的独立实例。检测依赖系统自带的 Windows PowerShell。使用 `--manual`、`--no-pause` 或 `--db` 时不会自动关闭或启动应用，请先手动退出对应实例。

### macOS / Linux 使用步骤

先彻底退出 Codex，运行工具后手动重新打开。

```bash
chmod +x ./codex-offline-zh-darwin-arm64
./codex-offline-zh-darwin-arm64
```

### 命令行参数（可选）

```powershell
# 自动查找并激活（默认会自动备份原 leveldb 目录）
.\codex-offline-zh-windows-amd64.exe

# 手动指定 Codex 的 Local Storage leveldb 目录
.\codex-offline-zh-windows-amd64.exe --db "C:\path\to\Local Storage\leveldb"

# 跳过备份 / 执行完不等待回车（适合脚本调用）
.\codex-offline-zh-windows-amd64.exe --no-backup --no-pause
```

## 从源码编译

需要 Go 1.24+：

```powershell
# 运行测试
go test -v ./...

# 编译当前平台二进制
go build -trimpath -ldflags="-s -w" -o codex-offline-zh.exe .
```

## 发布新版本（GitHub Actions）

仓库已配置 `.github/workflows/release.yml`：
- 推送到 `main` 分支会自动运行测试并构建全平台二进制作为 Workflow Artifact；
- 推送 `v*` 标签（例如 `git tag v0.1.0 && git push origin v0.1.0`）会自动编译全平台二进制、生成 `checksums.txt` 并发布到 GitHub Releases。

## 常见问题

- **提示「无法打开 Codex 缓存数据库」**：请检查是否还有后台实例占用数据库或目录权限不足。可从托盘彻底退出 Codex 后重试。
- **提示「等待初始化超时」**：60 秒内未确认默认实例和缓存均已就绪。工具不会强制关闭应用或写入汉化，请完成首次启动后重试。
- **提示「未自动找到 Codex 的 Local Storage 目录」**：请先至少启动过一次 Codex，再彻底退出后运行本工具。
- **更新 Codex 后会失效吗？**：常规更新不会清空用户缓存目录，通常不会失效；如果卸载重装、清理缓存或切换了新账号，重新运行一次本工具即可。
