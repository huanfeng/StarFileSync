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

## 快速开始

### 二进制

```sh
make build            # 需要 Go 与 pnpm；产物在 bin/starfilesync
./bin/starfilesync             # 默认监听 127.0.0.1:8730，数据目录为 ~/.config/starfilesync
./bin/starfilesync --listen 0.0.0.0:8730 --data-dir /srv/starfilesync --node-name nas
```

浏览器打开 `http://127.0.0.1:8730`。

### Docker

```sh
make docker           # 构建镜像 starfilesync:dev
docker run -d --name starfilesync \
  -e TZ=Asia/Shanghai \
  -v starfilesync-data:/data \
  -v /path/to/source:/source:ro \
  -p 8730:8730 \
  starfilesync:dev --node-name nas
```

- `TZ`：每日/每周/cron 计划按这个时区计算。不设置时容器使用 UTC。时区数据已内嵌在程序里，宿主机或镜像缺少 tzdata 也没关系。
- `--node-name`：快照按节点名归属。仓库在创建或连接时固定节点名；之后修改 `--node-name` 只影响新连接的仓库。
- 源目录建议只读挂载（`:ro`）。starfilesync 从不写源目录。

## 首次访问：设置管理员

第一次打开页面时会要求设置管理员密码，**在设置完成之前，任何能访问这个端口的人都可以抢先设置**。
默认只监听 127.0.0.1；如果监听 0.0.0.0（Docker 默认如此）或映射到局域网/公网，请启动后立刻完成设置，或先只在本机访问。

## 用 kopia 命令行恢复

在「仓库」页面点「导出恢复信息」，得到的文本里有对应端点的 `kopia repo connect …` 命令（密码以占位符给出）。
在任意装有 kopia 的机器上执行该命令连接仓库，然后：

```sh
kopia snapshot list --all
kopia snapshot restore <快照ID> /restore/target
```

请另行妥善保存仓库密码：丢失密码就无法解密仓库。

## 桌面托盘

桌面环境（Windows / Linux）可以用托盘程序 `starfilesync-tray` 查看任务状态、一键运行全部、暂停自动运行：

```sh
make build tray       # 需要 Rust 工具链；产物 bin/starfilesync 与 bin/starfilesync-tray
./bin/starfilesync-tray        # 与 starfilesync 放在同一目录；连不上引擎时会自动拉起旁边的 starfilesync
```

托盘配置（`tray.toml` 的位置与字段）、认证方式和平台支持见 [tray/README.md](tray/README.md)。Docker 和服务器部署不需要托盘。

## 多个来源与 SFTP

- 一个备份任务可以包含多个本机目录和单个文件，它们进入同一份快照，按原路径分层存放：`D:\Develop` 在快照中是 `D/Develop`。排除规则相对这个根书写，例如 `/D/Develop/SDK`、`node_modules/`、`*.apk`。
- 某个来源不存在时会跳过它并把运行记为「部分成功」，同时按通知规则告警；其余来源照常备份。
- SFTP 支持密码或私钥文件（私钥放在运行 StarFileSync 的机器上，填路径）。首次连接要核对并确认服务器的指纹，之后服务器密钥变化会拒绝连接。

## 完整性校验

由本节点维护的备份库每周自动校验一次：遍历全部版本，确认数据块都在，并完整读取约 5% 的文件。没有通过时每天重试，并发送通知。也可以在「备份库」页面手动校验。

## 其他

- 保留策略：任务未设置保留时永久保留全部快照。starfilesync 每次备份前都会把任务的保留设置写入该源目录的 kopia 策略，因此连接 kopia CLI 创建的仓库也不会误删快照；这类仓库的全局策略若不是永久保留，仓库页会有提示。
- 内存：未设置 `GOMEMLIMIT` 时，starfilesync 把 Go 软内存上限设为 768 MiB。百万文件级别的源请参考 `docs/perf-baseline.md`。
