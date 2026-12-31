# StarFileSync

StarFileSync（命令 `starfilesync`）是 Star 系列中的备份工具，自带 Web 管理界面。它把本机目录按计划保存到本地磁盘、SFTP、SMB、WebDAV 或 S3。

## 两种保存方式

| | 镜像 | 备份 |
|---|---|---|
| 目标里存的是 | **原样文件**，用资源管理器就能直接打开、复制 | 专用仓库（[kopia](https://kopia.io) v0.23.1 格式），需通过 Web 界面或 kopia 命令行查看 |
| 历史版本 | 没有；可用回收站把被删除、被覆盖的旧文件保留若干天 | 有，按小时/天/周/月保留 |
| 去重、压缩、加密 | 没有 | 有 |
| 源文件被误删 | 目标随之删除（大量删除会先拦下等你确认，开启回收站可找回） | 旧版本里仍可恢复 |
| 适合 | 不需要历史版本、希望随时直接查看或给其他服务使用的数据 | 代码、文档、配置等需要找回旧版本的数据 |

仓库格式是标准 kopia，所以即使 StarFileSync 不在了，也能用官方 kopia 命令行打开和恢复。

## 安装

### Windows

PowerShell 里执行（安装到当前用户，不需要管理员权限）：

```powershell
irm https://raw.githubusercontent.com/huanfeng/StarFileSync/main/scripts/install.ps1 | iex
```

或用 scoop：

```powershell
scoop bucket add huanfeng https://github.com/huanfeng/scoop-bucket
scoop install starfilesync
```

装好后托盘（任务栏右下角）出现图标，右键「打开 Web 配置」进入管理界面。也可以从 [Releases](https://github.com/huanfeng/StarFileSync/releases) 下载 zip，解压后运行 `starfilesync-tray.exe`。

| | 更新 | 卸载（保留配置与任务） |
|---|---|---|
| 脚本安装 | 托盘菜单「检查更新」，或重新执行安装命令 | `$env:STARFILESYNC_ACTION='uninstall'` 后重新执行安装命令 |
| scoop | 退出托盘后 `scoop update starfilesync` | 退出托盘后 `scoop uninstall starfilesync` |

### Linux（systemd）

支持 amd64 与 arm64：

```sh
curl -fsSL https://raw.githubusercontent.com/huanfeng/StarFileSync/main/scripts/install.sh | sudo sh
```

- 安装结束时显示管理地址和随机生成的初始密码。
- 更新：重新执行同一条命令。配置和数据保留，新版本启动失败时自动恢复旧版本；有任务正在运行时会拒绝更新。
- 卸载：在末尾加参数，`… | sudo sh -s -- uninstall`；再加 `--purge` 会同时删除配置与任务。
- 配置在 `/etc/starfilesync/starfilesync.env`，数据在 `/var/lib/starfilesync`。
- 服务默认以 root 运行，这样才能读取所有用户的文件。

访问 GitHub 困难时，两个安装脚本都支持指定加速前缀，见脚本开头的说明。

### Docker Compose

```sh
mkdir starfilesync && cd starfilesync
curl -fsSLO https://raw.githubusercontent.com/huanfeng/StarFileSync/main/compose.yaml
cat > .env <<'ENV'
STARFILESYNC_ADMIN_PASSWORD=换成至少 8 位的初始密码
SOURCE_DIR=/home
BACKUP_DIR=./backup
ENV
chmod 600 .env
docker compose up -d
```

要备份的目录在界面里显示为 `/source`（只读），存放备份的目录为 `/backup`。其他可设置项见 `compose.yaml` 开头。更新：`docker compose pull && docker compose up -d`。

### Docker

```sh
docker run -d --name starfilesync --restart unless-stopped --user 0:0 \
  -p 8730:8730 \
  -e TZ=Asia/Shanghai \
  -e STARFILESYNC_ADMIN_PASSWORD=换成至少8位的初始密码 \
  -v starfilesync-data:/data \
  -v /home:/source:ro \
  -v /path/to/backup:/backup \
  ghcr.io/huanfeng/starfilesync
```

- 镜像默认以 uid 10001 运行，读不了其他用户的私有文件，所以上面用 `--user 0:0`。
- `TZ`：每日/每周/cron 计划按这个时区计算，不设置时为 UTC。

## 网络与密码

- 管理界面是明文 HTTP，只应开放给可信的内网；从公网访问请放在 HTTPS 反向代理或 VPN 后面。
- 没有预设初始密码时，第一次打开页面会要求设置管理员密码，**在此之前任何能访问这个端口的人都可以抢先设置**。Windows 版只监听 127.0.0.1；自行监听其他地址时，请用 `STARFILESYNC_ADMIN_PASSWORD`（或 `…_FILE` 指向一个文件）预设。它只在首次启动时使用。

## 配置

| 命令行 | 环境变量 | 默认 |
|---|---|---|
| `--listen` | `STARFILESYNC_LISTEN` | `127.0.0.1:8730`（Docker 为 `0.0.0.0:8730`） |
| `--data-dir` | `STARFILESYNC_DATA_DIR` | 用户配置目录下的 `starfilesync`（Docker 为 `/data`） |
| `--node-name` | `STARFILESYNC_NODE_NAME` | 主机名 |

快照按节点名归属。备份库在创建或连接时固定节点名，之后修改只影响新连接的备份库。

## 用 kopia 命令行恢复

在「备份库」页面点「导出恢复信息」，得到的文本里有对应端点的 `kopia repo connect …` 命令（密码以占位符给出）。
在任意装有 kopia 的机器上执行该命令连接仓库，然后：

```sh
kopia snapshot list --all
kopia snapshot restore <快照ID> /restore/target
```

请另行妥善保存仓库密码：丢失密码就无法解密仓库。

## 桌面托盘

托盘 `starfilesync-tray` 与引擎 `starfilesync` 放在同一目录，启动后自动拉起引擎，并在它意外退出时重新启动。

- 图标颜色表示状态：青色为空闲，蓝点为运行中，红点为有错误，灰色为未连接引擎。
- 左键查看各任务状态；右键可打开 Web 配置、立即运行全部、暂停、设置开机自动启动、检查更新。

配置文件和平台支持见 [tray/README.md](tray/README.md)。Linux 桌面可自行构建托盘，服务器和 Docker 不需要。

## 镜像的误删防护与还原

- 防护：一次要删除的文件多于 50 个且超过目标的 10%，或内容将被改写的文件多于 50 个且超过目标的 30%（例如文件被批量加密）时，任务会暂停并通知，确认后才继续。源目录为空或无法访问时直接中止，不删除任何文件。阈值都可以在任务的高级选项里改。
- 回收站：被删除、被覆盖的旧文件移到目标下的 `.starfilesync-trash/<日期>/`，保留原来的目录结构，默认 30 天。
- 还原：任务列表里点镜像任务的「回收站」，按日期浏览，把文件或目录还原到源目录或其他目录。默认跳过已存在的文件；要找回被改写前的内容，打开「覆盖已存在的文件」。
- 手动还原时请复制回**源目录**，只复制到目标里的话，下一次镜像会再次把它们移走。
- 限制：同一个文件一天内多次变化时，回收站只留当天最后一次被替换的版本。要保留每个历史版本，请用备份模式。

## 多个来源与 SFTP

- 一个备份任务可以包含多个本机目录和单个文件，它们进入同一份快照，按原路径分层存放：`D:\Develop` 在快照中是 `D/Develop`。排除规则相对这个根书写，例如 `/D/Develop/SDK`、`node_modules/`、`*.apk`。
- 某个来源不存在时会跳过它并把运行记为「部分成功」，同时按通知规则告警；其余来源照常备份。
- SFTP 支持密码或私钥文件（私钥放在运行 StarFileSync 的机器上，填路径）。首次连接要核对并确认服务器的指纹，之后服务器密钥变化会拒绝连接。

## 完整性校验

由本节点维护的备份库每周自动校验一次：遍历全部版本，确认数据块都在，并完整读取约 5% 的文件。没有通过时每天重试，并发送通知。也可以在「备份库」页面手动校验。

## 其他

- 源目录：StarFileSync 从不写源目录。
- 保留策略：任务未设置保留时永久保留全部快照。starfilesync 每次备份前都会把任务的保留设置写入该源目录的 kopia 策略，因此连接 kopia CLI 创建的仓库也不会误删快照；这类仓库的全局策略若不是永久保留，仓库页会有提示。
- 内存：备份、镜像、维护和校验在临时工作进程（`starfilesync worker`，自动启动）里执行，跑完即退出，内存随之释放；常驻进程平时约占 30–60 MB。未设置 `GOMEMLIMIT` 时两者的 Go 软内存上限均为 256 MiB；百万文件级别的源可适当调高，参考 `docs/perf-baseline.md`。

## 开发

```sh
make build            # 需要 Go 与 pnpm；产物 bin/starfilesync
make tray             # 需要 Rust；产物 bin/starfilesync-tray
make docker           # 构建镜像 starfilesync:dev
SMOKE_MODE=binary scripts/smoke.sh   # 端到端冒烟
```

发布：更新 `VERSION`，提交后打同名标签（如 `v0.1.0`）并推送，GitHub Actions 会构建安装包和镜像并创建 Release。

许可证：[MIT](LICENSE)
