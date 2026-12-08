# 性能基线

日期：2026-12-08。测试：`WFS_BENCH_FILES=<N> [WFS_BENCH_PROFILE=<path>] go test -tags bench -run TestPerfBaseline -timeout 2h ./internal/backup/`（`internal/backup/bench_test.go`）。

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

## 环境

- CPU：AMD EPYC 7402，24 核 48 线程；GOMAXPROCS=48，NumCPU=48
- 内存：256 GB
- 文件系统：ZFS（数据目录与仓库在不同临时目录，均在此盘）
- Go：go1.26.4；kopia：v0.23.1
- 上传并行度：`Uploader.ParallelUploads` 未设置，由 kopia 取策略 `MaxParallelFileReads`，缺省为 `runtime.NumCPU()` = 48（源码 `snapshot/upload/upload.go` `effectiveParallelFileReads`）
