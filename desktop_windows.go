package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func lockBusy(err error) bool {
	return errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.Errno(33))
}

// Only the default Electron main process in this session. Never target the
// bundled CLI, renderers, standalone ChatGPT or custom user-data directories.
const findMain = `
$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
$session=(Get-Process -Id $PID).SessionId
$pkg=Get-AppxPackage -Name OpenAI.Codex | Select-Object -First 1
$installed=@{}
if ($pkg) {
 foreach ($name in 'Codex.exe','ChatGPT.exe') {
  $installed[(Join-Path $pkg.InstallLocation ('app\'+$name))]=$pkg.PackageFamilyName+'!App'
 }
}
foreach ($root in "$env:LOCALAPPDATA\Programs\Codex","$env:ProgramFiles\Codex") {
 $installed[(Join-Path $root 'Codex.exe')]=''
}
$apps=@(Get-CimInstance Win32_Process -Filter "SessionId=$session AND (Name='Codex.exe' OR Name='ChatGPT.exe')" | Where-Object {
 $_.ExecutablePath -and $installed.ContainsKey($_.ExecutablePath) -and $_.CommandLine -and
 $_.CommandLine -notmatch '(?i)--(type|user-data-dir|profile-directory)(=|\s|$)'
})
`

func powershell(script string) (string, error) {
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", findMain+script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func detectDesktop() (*desktop, error) {
	raw, err := powershell(`
if ($apps.Count -gt 1) { throw 'Multiple default instances' }
if ($apps.Count -eq 1) {
 $p=$apps[0]
 @{ID=$p.ProcessId;Born=$p.CreationDate.Ticks;Path=$p.ExecutablePath;AppID=$installed[$p.ExecutablePath]} | ConvertTo-Json -Compress
} elseif ($pkg) {
 $entry=(Get-AppxPackageManifest -Package $pkg.PackageFullName).Package.Applications.Application |
  Where-Object { $_.Id -eq 'App' } | Select-Object -First 1
 if (!$entry) { throw 'Cannot identify Codex application entry' }
 @{AppID=$pkg.PackageFamilyName+'!'+$entry.Id} | ConvertTo-Json -Compress
} else {
 foreach ($root in "$env:LOCALAPPDATA\Programs\Codex","$env:ProgramFiles\Codex") {
  $exe=Join-Path $root 'Codex.exe'
  if (Test-Path -LiteralPath $exe -PathType Leaf) {
   @{Path=$exe} | ConvertTo-Json -Compress
   break
  }
 }
}`)
	if err != nil || raw == "" {
		return nil, err
	}
	var p struct {
		ID          uint32
		Born        int64
		Path, AppID string
	}
	if err = json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, err
	}
	app := &desktop{
		label: fmt.Sprintf("(%s, PID %d)", filepath.Base(p.Path), p.ID),
		close: func(force bool) error {
			action := `[void]$proc.CloseMainWindow()`
			if force {
				action = `$proc.Kill()`
			}
			result, err := powershell(fmt.Sprintf(`
$match=$apps | Where-Object { $_.ProcessId -eq %d -and $_.CreationDate.Ticks -eq %d }
if ($match) {
 $proc=Get-Process -Id $match.ProcessId
 if ([Math]::Abs($proc.StartTime.Ticks - $match.CreationDate.Ticks) -gt 10 -or $proc.Path -ne $match.ExecutablePath) { throw 'Process changed' }
 %s
 if (!$proc.WaitForExit(5000)) { 'timeout' }
} elseif ($apps.Count) { throw 'Process changed' }
`, p.ID, p.Born, action))
			if err != nil {
				return err
			}
			if result != "" {
				return fmt.Errorf("进程 %d 仍在运行，可能已最小化到托盘", p.ID)
			}
			return nil
		},
		restart: func() error {
			cmd := exec.Command(p.Path)
			if p.AppID != "" {
				cmd = exec.Command(filepath.Join(os.Getenv("SystemRoot"), "explorer.exe"), "shell:AppsFolder\\"+p.AppID)
			}
			if err := cmd.Start(); err != nil {
				return err
			}
			return cmd.Process.Release()
		},
	}
	if p.ID == 0 {
		app.close = nil
		app.label = ""
	}
	return app, nil
}
