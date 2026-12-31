# StarFileSync 一键安装 / 更新 / 卸载（Windows x64，安装到当前用户，不需要管理员权限）。
#   安装或更新: irm https://raw.githubusercontent.com/huanfeng/StarFileSync/main/scripts/install.ps1 | iex
#   卸载:       $env:STARFILESYNC_ACTION='uninstall'; irm <同上地址> | iex
# 可用环境变量（在命令前设置）:
#   STARFILESYNC_VERSION       指定版本，如 0.1.0；默认最新
#   STARFILESYNC_DIR           安装目录，默认 %LOCALAPPDATA%\Programs\StarFileSync
#   STARFILESYNC_MIRROR        GitHub 加速前缀，如 https://gh-proxy.com/
#   STARFILESYNC_NO_AUTOSTART  设为 1 时首次安装不设开机自动启动
#   STARFILESYNC_FORCE         设为 1 时，有备份正在运行也继续（运行会被中断，下次自动接着做）
#   STARFILESYNC_ACTION        设为 uninstall 时卸载；再设 STARFILESYNC_PURGE=1 会同时删除配置与任务，不影响已有的备份
# 重复执行即更新：保留配置和数据，新版本不能运行时自动恢复旧版本。
# 请用上面的命令运行。本文件不带 BOM，另存后用 Windows PowerShell 5.1 直接执行会出现乱码。

# 放在脚本块里执行：不改动当前会话的变量和设置，出错也不会关掉窗口
& {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue'   # PowerShell 5.1 显示进度条时下载极慢
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    $repo = 'huanfeng/StarFileSync'
    $dir = if ($env:STARFILESYNC_DIR) { $env:STARFILESYNC_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\StarFileSync' }
    $dir = [IO.Path]::GetFullPath($dir).TrimEnd('\')
    $tray = Join-Path $dir 'starfilesync-tray.exe'
    $engine = Join-Path $dir 'starfilesync.exe'
    $dataDir = Join-Path $env:APPDATA 'starfilesync'
    $runKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Run'
    $shortcut = Join-Path ([Environment]::GetFolderPath('Programs')) 'StarFileSync.lnk'
    $files = 'starfilesync.exe', 'starfilesync-tray.exe', 'README.txt', 'LICENSE'
    $force = $env:STARFILESYNC_FORCE -eq '1'

    function Say($m) { Write-Host "==> $m" -ForegroundColor Cyan }

    # 只处理从安装目录启动的进程，不影响放在别处的副本
    function Get-Running {
        @(Get-Process -Name 'starfilesync', 'starfilesync-tray' -ErrorAction SilentlyContinue |
            Where-Object { $_.Path -and ((Split-Path $_.Path) -eq $dir) })
    }

    function Assert-Idle {
        if ($force -or (Get-Running).Count -eq 0) { return }
        $busy = $false
        try {
            # 托盘可用 tray.toml 改地址和数据目录，这里跟随它的设置
            $url = 'http://127.0.0.1:8730'; $data = $dataDir
            $toml = Join-Path $dataDir 'tray.toml'
            if (Test-Path $toml) {
                $text = [IO.File]::ReadAllText($toml)
                if ($text -match '(?m)^\s*url\s*=\s*["'']([^"'']+)["'']') { $url = $Matches[1].TrimEnd('/') }
                if ($text -match "(?m)^\s*data_dir\s*=\s*'([^']+)'") { $data = $Matches[1] }
                elseif ($text -match '(?m)^\s*data_dir\s*=\s*"([^"]+)"') { $data = $Matches[1].Replace('\\', '\') }
            }
            $token = [IO.File]::ReadAllText((Join-Path $data 'local-token')).Trim()
            $status = Invoke-RestMethod "$url/api/status" -Headers @{ Authorization = "Bearer $token" } -TimeoutSec 5
            $busy = @($status | Where-Object { $_.running }).Count -gt 0
        } catch { }   # 引擎没有响应时没有可保护的运行
        if ($busy) { throw '有任务正在运行，请等它完成后再试。要强制继续，先执行 $env:STARFILESYNC_FORCE=1' }
    }

    # 先停托盘：它是引擎的守护者，引擎会随它一起结束
    function Stop-App {
        foreach ($name in 'starfilesync-tray', 'starfilesync') {
            Get-Running | Where-Object { $_.ProcessName -eq $name } | Stop-Process -Force -ErrorAction SilentlyContinue
            Start-Sleep -Milliseconds 300
        }
        for ($i = 0; $i -lt 50 -and (Get-Running).Count; $i++) { Start-Sleep -Milliseconds 200 }
        if ((Get-Running).Count) { throw '无法结束正在运行的 StarFileSync，请从托盘退出后重试' }
    }

    if ($env:STARFILESYNC_ACTION -eq 'uninstall') {
        Assert-Idle
        Stop-App
        $cmd = (Get-ItemProperty $runKey -Name StarFileSync -ErrorAction SilentlyContinue).StarFileSync
        if ($cmd -eq "`"$tray`"") { Remove-ItemProperty $runKey -Name StarFileSync }
        if (Test-Path $shortcut) { Remove-Item $shortcut }
        # 只删自己安装的文件，目录里有别的东西时保留目录
        foreach ($f in $files) { $p = Join-Path $dir $f; if (Test-Path $p) { Remove-Item $p -Force } }
        if ((Test-Path $dir) -and -not (Get-ChildItem $dir -Force)) { Remove-Item $dir }
        if ($env:STARFILESYNC_PURGE -eq '1') {
            if (Test-Path $dataDir) { Remove-Item $dataDir -Recurse -Force }
            Say '已卸载，并删除了配置与任务。存储位置上的备份没有改动'
        } else {
            Say "已卸载。配置与任务保留在 $dataDir，重新安装后可继续使用"
        }
        return
    }

    if (-not [Environment]::Is64BitOperatingSystem) { throw '仅支持 64 位 Windows' }
    if ($dir -match '[\\/]scoop[\\/]apps[\\/]') { throw '这是 scoop 安装的版本，请用 scoop update starfilesync 更新' }

    $mirror = $env:STARFILESYNC_MIRROR
    $version = $env:STARFILESYNC_VERSION
    if (-not $version) {
        try {
            $version = (Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest" -TimeoutSec 30).tag_name
        } catch {
            throw "无法查询最新版本：$($_.Exception.Message)。可用 STARFILESYNC_VERSION 指定版本后重试"
        }
    }
    $version = $version.TrimStart('v')
    if ($version -notmatch '^\d+\.\d+\.\d+$') { throw "无法识别版本号 $version" }

    $current = $null
    if (Test-Path $engine) { try { $current = "$(& $engine version)".Trim() } catch { } }
    if ($current -eq $version -and (Test-Path $tray) -and -not $force) {
        Say "已是 $version，无需更新"
        if (-not (Get-Running).Count) { Start-Process $tray -WorkingDirectory $dir }
        return
    }

    $name = "starfilesync-$version-windows-x86_64.zip"
    $gh = "https://github.com/$repo/releases/download/v$version"
    $base = $env:STARFILESYNC_BASE_URL   # 自建下载源：其下直接放发布包与 SHA256SUMS
    $tmp = Join-Path ([IO.Path]::GetTempPath()) ('starfilesync-' + [Guid]::NewGuid().ToString('N'))
    New-Item -ItemType Directory $tmp | Out-Null
    try {
        # 校验值只取自 GitHub，或你自己指定的镜像 / 下载源；内置的加速站只用来下载文件本身
        $sums = Join-Path $tmp 'SHA256SUMS'
        $sumSources = if ($base) { @($base) } else { @($gh) + $(if ($mirror) { "$mirror$gh" }) }
        $want = $null
        foreach ($src in $sumSources) {
            try {
                Invoke-WebRequest "$src/SHA256SUMS" -OutFile $sums -UseBasicParsing -TimeoutSec 60
                $line = Get-Content $sums | Where-Object { ($_ -split '\s+')[1] -eq $name } | Select-Object -First 1
                if ($line) { $want = ($line -split '\s+')[0]; break }
            } catch { }
        }
        if (-not $want) { throw "无法取得 $version 的校验值。访问不了 GitHub 时可用 STARFILESYNC_MIRROR 指定你信任的加速前缀" }

        Say "下载 StarFileSync $version"
        $zip = Join-Path $tmp $name
        $sources = if ($base) { @($base) } else {
            @($(if ($mirror) { "$mirror$gh" }), $gh, "https://gh-proxy.com/$gh", "https://ghproxy.net/$gh") | Where-Object { $_ }
        }
        $ok = $false
        foreach ($src in $sources) {
            try { Invoke-WebRequest "$src/$name" -OutFile $zip -UseBasicParsing -TimeoutSec 600 } catch { continue }
            if ((Get-FileHash $zip -Algorithm SHA256).Hash -eq $want) { $ok = $true; break }
            Write-Warning '校验不符，换下一个下载源'
        }
        if (-not $ok) { throw '下载失败' }

        $new = Join-Path $tmp 'new'
        Expand-Archive $zip -DestinationPath $new
        $got = "$(& (Join-Path $new 'starfilesync.exe') version)".Trim()
        if ($got -ne $version) { throw "发布包自报版本为 $got，与 $version 不符" }
        if (-not (Test-Path (Join-Path $new 'starfilesync-tray.exe'))) { throw '发布包里缺少托盘程序' }

        Assert-Idle
        Stop-App
        Say "安装到 $dir"
        New-Item -ItemType Directory $dir -Force | Out-Null
        $old = Join-Path $tmp 'old'
        New-Item -ItemType Directory $old | Out-Null
        foreach ($f in $files) { $p = Join-Path $dir $f; if (Test-Path $p) { Copy-Item $p $old } }
        try {
            foreach ($f in $files) { $p = Join-Path $new $f; if (Test-Path $p) { Copy-Item $p $dir -Force } }
            Get-ChildItem $dir -Filter *.exe | Unblock-File
            Start-Process $tray -WorkingDirectory $dir
            Start-Sleep 4
            if (-not (Get-Running | Where-Object { $_.ProcessName -eq 'starfilesync-tray' })) { throw '托盘没有保持运行' }
        } catch {
            if (-not $current) { throw }
            $why = $_.Exception.Message
            Stop-App
            Get-ChildItem $old | Copy-Item -Destination $dir -Force
            Start-Process $tray -WorkingDirectory $dir
            throw "新版本没能启动（$why），已恢复到 $current"
        }
    } finally {
        Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
    }

    if ($current) { Say "已从 $current 更新到 $version"; return }

    # 以下只在首次安装时做，之后不覆盖用户的选择
    $ws = New-Object -ComObject WScript.Shell
    $lnk = $ws.CreateShortcut($shortcut)
    $lnk.TargetPath = $tray
    $lnk.WorkingDirectory = $dir
    $lnk.Save()
    if ($env:STARFILESYNC_NO_AUTOSTART -ne '1') {
        # 与托盘菜单「开机自动启动」写同一项，随时可在菜单里关闭
        if (-not (Test-Path $runKey)) { New-Item $runKey -Force | Out-Null }
        Set-ItemProperty $runKey -Name StarFileSync -Value "`"$tray`""
    }
    Say "StarFileSync $version 已安装并启动，托盘图标在任务栏右下角"
    Write-Host '    管理界面: http://127.0.0.1:8730（首次打开时设置管理员密码）'
    if ($env:STARFILESYNC_NO_AUTOSTART -ne '1') { Write-Host '    已设为开机自动启动，可在托盘右键菜单里关闭' }
}
