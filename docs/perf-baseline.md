# 性能基线

日期：2026-12-08。测试：`WFS_BENCH_FILES=<N> go test -tags bench -run TestPerfBaseline -timeout 2h ./internal/backup/`（`internal/backup/bench_test.go`）。

数据集：1000 个目录，文件均匀分布，每个文件 0–8KiB 随机内容（不可压缩），确定性种子。仓库为本机 local 端点，加密，默认压缩设置。

| 文件数 | 数据大小 | 首次备份 | 无变化重扫 | 0.1% 变化增量 | 峰值 HeapInuse | VmHWM |
|---|---|---|---|---|---|---|
| 100,000 | 390.4 MiB | 4.59 s | 0.95 s | 0.88 s（100 个文件） | 897.6 MiB | 835 MiB |
| 1,000,000 | 3907.4 MiB | 42.19 s | 4.45 s | 5.18 s（1000 个文件） | 1409.9 MiB | 1361 MiB |

## 断言结果

- 无变化重扫 < 首次的 30%：通过（100 万文件时为 10.5%）。
- 峰值 HeapInuse < 1GiB：100 万文件时 **未通过**（1409.9 MiB），10 万文件时通过（897.6 MiB）。阈值未放宽，留待后续分析。

说明：HeapInuse 与 VmHWM 是整个测试进程的数值，包含测试自身（文件生成、本机存储 SQLite 等）与 Go GC 未回收的垃圾，不等于备份引擎的稳态内存。10 万文件时 HeapInuse 已接近 900 MiB，说明内存随文件数增长明显，后续需用 pprof 区分 kopia 上传的目录缓存与其他开销。

## 环境

- CPU：48 核（AMD EPYC 7402 24-Core Processor）
- 内存：256 GB
- 文件系统：ZFS（数据目录与仓库在不同临时目录，均在此盘）
- Go：go1.26.4；kopia：v0.23.1
