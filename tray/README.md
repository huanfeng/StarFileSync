# starfilesync-tray

StarFileSync 的桌面托盘程序。它常驻在系统托盘，不开窗口：

- **图标**：显示四种状态，分别是空闲、运行中（蓝点）、有错误（红点）和引擎未连接（灰色）。
- **悬停提示**：一行汇总，例如「StarFileSync：3 个任务，1 个运行中，1 个失败」。全局暂停时末尾加「（已暂停）」。
- **左键**：打开任务面板，列出每个任务的状态、运行进度、上次运行时间和最近一次错误。
- **右键菜单**：打开 Web 配置、立即运行全部、暂停所有任务、失败时通知、开机自动启动（仅 Windows，写当前用户的启动项）、检查更新（仅 Windows）、退出。
- **通知**：任务从正常变成失败或待确认时，弹出系统通知。点击通知会打开 Web 配置页。

「检查更新」第一次点只查询 GitHub 上的最新版本，发现新版本后再点一次才安装：它会打开一个 PowerShell 窗口运行 `scripts/install.ps1`。由 scoop 安装时只提示用 scoop 更新。

托盘每 3 秒向引擎拉取一次状态，连续 2 次失败就把图标切到「引擎未连接」。

## 构建

```sh
cd tray
cargo build --release   # 产物：tray/target/release/starfilesync-tray（Windows 为 starfilesync-tray.exe）
```

依赖 crates.io 上的 [`windui`](https://crates.io/crates/windui) 0.40。常驻模式目前支持 Windows 和 Linux（X11；Wayland 会话需要开启 XWayland）。macOS 还不支持，在 macOS 上启动会直接报错退出。

## 配置

配置文件是可选的，位置是 `<用户配置目录>/starfilesync/tray.toml`（Linux 为 `~/.config/starfilesync/tray.toml`，Windows 为 `%AppData%\starfilesync\tray.toml`）。可以用环境变量 `STARFILESYNC_TRAY_CONFIG` 指定其他路径。

```toml
url = "http://127.0.0.1:8730"                 # 引擎地址，默认值即此；主机请写 127.0.0.1
data_dir = "/home/me/.config/starfilesync"   # 引擎数据目录，默认与引擎的默认值相同
```

`url` 的主机请写 `127.0.0.1`，不要写 `localhost` 或局域网地址。原因有两个：本机令牌只接受来自回环地址的请求；托盘拉起引擎时固定监听 `127.0.0.1:<端口>`。

配置文件格式有误时，托盘改用默认值，并弹出一条通知说明原因。

## 认证与拉起引擎

- 托盘读取 `<data_dir>/local-token`，用 `Authorization: Bearer <令牌>` 访问引擎。令牌由引擎生成，只接受来自本机回环地址的请求，不需要配置密码。
- 启动时如果连不上引擎，而托盘可执行文件旁边有 `starfilesync`（或 `starfilesync.exe`），托盘会以 `--listen 127.0.0.1:<url 中的端口> --data-dir <data_dir>` 把它拉起来，并在 10 秒内重试连接。引擎第一次启动时才生成令牌，所以连上后托盘会重新读一次令牌。
- 由托盘拉起的引擎意外退出时，托盘会在 30 秒内重新拉起它并弹出通知，避免备份无声停掉。
- Windows 上引擎日志写入 `<data_dir>\engine.log`，超过 10 MB 时轮换为 `engine.old.log`。
- 退出托盘时，只结束由它拉起的引擎，外部启动的引擎不受影响。Unix 上先发 SIGTERM，5 秒后仍未退出再强制结束。Windows 上会直接结束引擎进程，引擎没有机会优雅关闭，正在进行的运行会被中断。
- 托盘异常结束（崩溃或被强杀）时，它拉起的引擎也会随之结束，不会留下孤儿进程。Linux 上靠 `PR_SET_PDEATHSIG` 发 SIGTERM；Windows 上引擎放在带 `KILL_ON_JOB_CLOSE` 的 Job Object 里。macOS 不支持常驻模式，不涉及这一条。
- 令牌不被引擎接受（401）时，悬停提示显示「StarFileSync：认证失败（本机令牌）」，图标显示为未连接。
- 托盘只允许运行一个实例。再次启动时，已运行的实例会打开面板。

## 自检

在没有桌面会话的机器上，可以只跑一轮检查。它会依次读配置、读令牌、拉取状态，打印提示文字和图标状态，然后退出，不会创建托盘：

```sh
STARFILESYNC_TRAY_SELFTEST=1 STARFILESYNC_TRAY_CONFIG=/path/to/tray.toml ./starfilesync-tray
```

退出码：0 表示拉取成功，1 表示连不上引擎，2 表示配置文件有误。

## 开发

```sh
cargo fmt --check && cargo clippy -- -D warnings && cargo test
```

`state.rs`（状态汇总与判定）、`engine.rs`（配置与端口解析）、`client.rs`（令牌与请求）和 `icon.rs`（图标像素）都有单元测试。
