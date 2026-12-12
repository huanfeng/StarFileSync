# wind-filesync

wind-filesync（命令 `wfs`）是一个自带 Web 管理界面的备份节点：把本机目录按计划备份到本地磁盘、S3、WebDAV 或 SMB。
底层仓库格式就是 [kopia](https://kopia.io)（v0.23.1），所以即使 wfs 不在了，也能用官方 kopia 命令行打开和恢复仓库。

## 快速开始

### 二进制

```sh
make build            # 需要 Go 与 pnpm；产物在 bin/wfs
./bin/wfs             # 默认监听 127.0.0.1:8730，数据目录为 ~/.config/wind-filesync
./bin/wfs --listen 0.0.0.0:8730 --data-dir /srv/wfs --node-name nas
```

浏览器打开 `http://127.0.0.1:8730`。

### Docker

```sh
make docker           # 构建镜像 wind-filesync:dev
docker run -d --name wfs \
  -e TZ=Asia/Shanghai \
  -v wfs-data:/data \
  -v /path/to/source:/source:ro \
  -p 8730:8730 \
  wind-filesync:dev --node-name nas
```

- `TZ`：每日/每周/cron 计划按这个时区计算。不设置时容器使用 UTC。时区数据已内嵌在程序里，宿主机或镜像缺少 tzdata 也没关系。
- `--node-name`：快照按节点名归属。仓库在创建或连接时固定节点名；之后修改 `--node-name` 只影响新连接的仓库。
- 源目录建议只读挂载（`:ro`）。wfs 从不写源目录。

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

桌面环境（Windows / Linux）可以用托盘程序 `wfs-tray` 查看任务状态、一键运行全部、暂停自动运行：

```sh
make build tray       # 需要 Rust 工具链；产物 bin/wfs 与 bin/wfs-tray
./bin/wfs-tray        # 与 wfs 放在同一目录；连不上引擎时会自动拉起旁边的 wfs
```

托盘配置（`tray.toml` 的位置与字段）、认证方式和平台支持见 [tray/README.md](tray/README.md)。Docker 和服务器部署不需要托盘。

## 其他

- 保留策略：任务未设置保留时永久保留全部快照。wfs 每次备份前都会把任务的保留设置写入该源目录的 kopia 策略，因此连接 kopia CLI 创建的仓库也不会误删快照；这类仓库的全局策略若不是永久保留，仓库页会有提示。
- 内存：未设置 `GOMEMLIMIT` 时，wfs 把 Go 软内存上限设为 768 MiB。百万文件级别的源请参考 `docs/perf-baseline.md`。
