# 性能基线

> 下文「结果」「断言结果」「堆剖面」是修复前的数据；修复后的数字见「修复后」一节。

日期：2026-12-08。测试：`STARFILESYNC_BENCH_FILES=<N> [STARFILESYNC_BENCH_PROFILE=<path>] go test -tags bench -run TestPerfBaseline -timeout 2h ./internal/backup/`（`internal/backup/bench_test.go`）。

数据集：1000 个目录，文件均匀分布，每个文件 0–8KiB 随机内容（不可压缩），确定性种子。仓库为本机 local 端点，加密，默认压缩设置。

每个阶段开始前执行 `runtime.GC()` + `debug.FreeOSMemory()` 并重置 VmHWM（写 `/proc/self/clear_refs`），记录基线 HeapInuse；阶段内每 200ms 采样 HeapInuse（Run 返回后补采一次）取峰值；断言对象为「峰值 − 基线」是否小于 1GiB。

## 结果

| 文件数 | 数据大小 | 阶段 | 耗时 | 基线 HeapInuse | 峰值 HeapInuse | 增量 | VmHWM（该阶段） |
|---|---|---|---|---|---|---|---|
| 100,000 | 390.4 MiB | 首次备份 | 4.62 s | 14.3 MiB | 484.3 MiB | 470.0 MiB | 450 MiB |
| 100,000 | | 无变化重扫 | 0.92 s | 146.2 MiB | 265.3 MiB | 119.1 MiB | 311 MiB |
| 100,000 | | 0.1% 变化（100 个文件） | 0.91 s | 146.4 MiB | 367.2 MiB | 220.8 MiB | 375 MiB |
| 1,000,000 | 3907.4 MiB | 首次备份 | 42.43 s | 14.6 MiB | 1329.9 MiB | **1315.3 MiB** | 1276 MiB |
| 1,000,000 | | 无变化重扫 | 4.84 s | 198.3 MiB | 831.0 MiB | 632.7 MiB | 869 MiB |
| 1,000,000 | | 0.1% 变化（1000 个文件） | 5.42 s | 198.8 MiB | 961.5 MiB | 762.7 MiB | 931 MiB |

## 断言结果

- 无变化重扫 < 首次的 30%：通过（100 万文件时为 11.4%）。
- 各阶段 HeapInuse 峰值增量 < 1GiB：10 万文件通过；100 万文件时首次备份 **未通过**（1315.3 MiB）。阈值未放宽，等待裁定。
- 注：峰值是 HeapInuse，含尚未被 GC 回收的垃圾，受 GC 步调影响；增量并不等于存活数据量。

## 首次备份（100 万文件）峰值时的堆剖面

用采样器在 HeapInuse 超过 512 MiB 且创新高时写出的最后一份 `pprof.WriteHeapProfile`（inuse_space；剖面反映最近一次 GC 时的存活堆，合计 700 MB，低于 1330 MiB 的 HeapInuse 峰值，差额是 GC 前的垃圾和碎片）。flat 前 10：

| flat | 占比 | 分配点 |
|---|---|---|
| 213.04 MB | 30.4% | kopia `repo/content/index.Builder.Add` |
| 178.63 MB | 25.5% | kopia `internal/gather.(*chunkAllocator).allocChunk` |
| 160.00 MB | 22.9% | klauspost `zstd.(*fastBase).ensureHist` |
| 61.31 MB | 8.8% | klauspost `zstd.encoderOptions.encoder` |
| 44.05 MB | 6.3% | klauspost `zstd.(*blockEnc).init` |
| 21.24 MB | 3.0% | klauspost `zstd.(*Encoder).Reset` |
| 7.05 MB | 1.0% | `runtime.mallocgc` |
| 1.13 MB | 0.2% | kopia `content.(*WriteManager).addToPackUnlocked` |
| 0.50 MB | 0.1% | klauspost `zstd.NewWriter` |
| 0 | 0% | `TestPerfBaseline`（测试自身约 9.7 MB cum） |

结论（仅限剖面支持的部分）：

- 存活堆主要来自 kopia 写入路径：`content.WriteManager.WriteContent` 累计 71%（约 497 MB）。其中内容索引构建（`index.Builder.Add`，随写入内容数增长，约 213 MB）和 pack 缓冲分配（`gather` 的 chunk 分配器，约 179 MB）是最大两项。
- zstd 编码器（`ensureHist`、`encoder`、`blockEnc.init`、`Encoder.Reset`）合计约 287 MB（41%），与并行度相关：每个并发写入者各持有编码器，并行度为 kopia 默认值（见下）。
- 测试自身开销很小（约 9.7 MB），因此阶段增量基本由备份引擎（kopia）产生。
- 剖面只覆盖一个时间点，不能据此判断增长曲线；10 万与 100 万文件的峰值增量比（470 → 1315 MiB）是亚线性的，本文不推断「内存随文件数线性增长」。

## 修复后（2026-12-08，最终评审 R14/I4）

三项措施（均已默认启用）：

1. 上传并行度 `Uploader.ParallelUploads = min(NumCPU, 8)`（不写仓库策略）。
2. 上传期间每新哈希 10 万个文件中途 Flush 写会话，把内存中的内容索引写成索引 blob。
3. 未设置 `GOMEMLIMIT` 时软内存上限 768 MiB（`cmd/starfilesync/main.go`；基线测试同样设置）。

分项对比用 `STARFILESYNC_BENCH_PARALLEL=<n>`、`STARFILESYNC_BENCH_FLUSH_EVERY=<n>`（0 = 不中途 Flush）、`STARFILESYNC_BENCH_NO_MEMLIMIT=1` 关闭对应措施。
同一台机器、同一天顺序执行（测试二进制相同）；「修复前」一行是关闭全部三项后重测，和上文 1315 MiB 的旧数据有正常波动。

### 100 万文件，各阶段 HeapInuse 峰值增量与耗时

| 配置 | 首次备份 耗时 | 首次备份 增量 | 首次 VmHWM | 无变化重扫 耗时 / 增量 | 0.1% 变化 耗时 / 增量 | 断言 |
|---|---|---|---|---|---|---|
| 修复前（并行 48，不 Flush，无上限） | 42.1 s | **1245.5 MiB** | 1216 MiB | 2.73 s / 575.7 MiB | 3.58 s / 751.0 MiB | 首次未通过 |
| 仅措施 1（并行 8） | 51.4 s | 988.4 MiB | 1056 MiB | 3.53 s / 231.3 MiB | 3.95 s / 245.9 MiB | 通过（余量很小） |
| 仅措施 2（中途 Flush） | 52.8 s | 729.9 MiB | 737 MiB | 2.56 s / 635.8 MiB | 3.83 s / 657.7 MiB | 通过 |
| 仅措施 3（768 MiB 软上限） | 42.0 s | 696.6 MiB | 752 MiB | 2.69 s / 509.1 MiB | 3.55 s / 470.3 MiB | 通过 |
| **三项全开（默认）** | 64.3 s | **510.9 MiB** | 549 MiB | 3.42 s / 208.2 MiB | 3.56 s / 215.1 MiB | 通过 |

### 10 万文件，三项全开

| 阶段 | 耗时 | 基线 HeapInuse | 峰值 HeapInuse | 增量 | VmHWM |
|---|---|---|---|---|---|
| 首次备份 | 5.46 s | 14.5 MiB | 319.2 MiB | 304.7 MiB | 335 MiB |
| 无变化重扫 | 0.69 s | 91.3 MiB | 168.6 MiB | 77.2 MiB | 237 MiB |
| 0.1% 变化（100 个文件） | 0.73 s | 91.5 MiB | 197.0 MiB | 105.5 MiB | 240 MiB |

结论：

- 三项全开后百万文件首备增量 510.9 MiB（修复前 1245.5 MiB），所有阶段都在 1 GiB 以内；无变化重扫为首备的 5.3%（< 30%）。
- 代价是首备耗时：42 s → 64 s（+53%）。单开措施 1 或措施 2 各增加约 10 s，单开措施 3 不变；三项叠加后增加约 22 s（软上限下 GC 更频繁，原因未进一步剖析）。
  这是在本地 ZFS、48 线程上的数字；目标是网络存储时上传带宽通常才是瓶颈，影响应更小（未测）。
- 软上限是「软」的：存活数据超过 768 MiB 时 Go 不会 OOM，只会更频繁地 GC。

## 子进程执行与 256 MiB 上限（2026-12-31）

备份、镜像、维护、校验改为在临时子进程执行（`internal/worker`），软上限从 768 MiB 降为 256 MiB。原因：备份结束后常驻进程仍占几百 MB；其中约 100 MB 是 kopia `gather` 的缓冲池（加密用的 8 MiB 连续缓冲区），进程内无法释放。

本机对比（单备份库，本地磁盘；首次备份）：

| 软上限 | 33 万个 300 字节文件：耗时 / 峰值 RSS | 300 个文件共 3 GB：耗时 / 峰值 RSS |
|---|---|---|
| 768 MiB | 13.2 s / 289 MiB | 6.9 s / 352 MiB |
| 512 MiB | 14.9 s / 288 MiB | 8.2 s / 345 MiB |
| 384 MiB | 12.1 s / 321 MiB | 6.2 s / 381 MiB |
| 256 MiB | 12.7 s / 278 MiB | 5.6 s / 284 MiB |

实机（Windows，33 万文件 / 100 GB，两个 SFTP 备份库，增量）：常驻进程 34 MB，子进程峰值 244 MB；改动前常驻进程空闲时 40–290 MB，峰值 645 MB。百万文件在 256 MiB 下未测。

## 环境

- CPU：AMD EPYC 7402，24 核 48 线程；GOMAXPROCS=48，NumCPU=48
- 内存：256 GB
- 文件系统：ZFS（数据目录与仓库在不同临时目录，均在此盘）
- Go：go1.26.4；kopia：v0.23.1
- 上传并行度：修复前 `Uploader.ParallelUploads` 未设置，由 kopia 取策略 `MaxParallelFileReads`，缺省为 `runtime.NumCPU()` = 48（源码 `snapshot/upload/upload.go` `effectiveParallelFileReads`）；修复后固定为 min(NumCPU, 8) = 8
