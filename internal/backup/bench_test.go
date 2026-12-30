//go:build bench

package backup

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/pprof"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func benchFiles(t *testing.T) int {
	n := 100000
	if v := os.Getenv("STARFILESYNC_BENCH_FILES"); v != "" {
		x, err := strconv.Atoi(v)
		if err != nil || x <= 0 {
			t.Fatalf("STARFILESYNC_BENCH_FILES 非法: %q", v)
		}
		n = x
	}
	return n
}

// genFile 写入第 i 个文件；内容由 (seed, i, gen) 决定，大小 0–8KiB。
func genFile(root string, i int, gen int64) (int64, error) {
	r := rand.New(rand.NewSource(int64(i)*7919 + gen))
	buf := make([]byte, r.Intn(8*1024+1))
	r.Read(buf)
	p := filepath.Join(root, fmt.Sprintf("d%04d", i%1000), fmt.Sprintf("f%07d.dat", i))
	return int64(len(buf)), os.WriteFile(p, buf, 0o644)
}

func forEachParallel(t *testing.T, ids []int, fn func(i int) (int64, error)) int64 {
	t.Helper()
	var total int64
	var mu sync.Mutex
	var wg sync.WaitGroup
	ch := make(chan int, 1024)
	for w := 0; w < 32; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var local int64
			failed := false
			for i := range ch {
				if failed {
					continue // 出错后继续排空通道，避免生产者阻塞
				}
				n, err := fn(i)
				if err != nil {
					t.Error(err)
					failed = true
					continue
				}
				local += n
			}
			mu.Lock()
			total += local
			mu.Unlock()
		}()
	}
	for _, i := range ids {
		ch <- i
	}
	close(ch)
	wg.Wait()
	return total
}

func vmHWM() string {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return "n/a"
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmHWM:") {
			return strings.TrimSpace(strings.TrimPrefix(l, "VmHWM:"))
		}
	}
	return "n/a"
}

func TestPerfBaseline(t *testing.T) {
	// 与 cmd/starfilesync/main.go 一致：未设置 GOMEMLIMIT 时软内存上限 768 MiB。
	if os.Getenv("GOMEMLIMIT") == "" && os.Getenv("STARFILESYNC_BENCH_NO_MEMLIMIT") == "" {
		prev := debug.SetMemoryLimit(768 << 20)
		t.Cleanup(func() { debug.SetMemoryLimit(prev) })
	}
	if v := os.Getenv("STARFILESYNC_BENCH_PARALLEL"); v != "" { // 仅用于分项对比
		x, err := strconv.Atoi(v)
		if err != nil {
			t.Fatalf("STARFILESYNC_BENCH_PARALLEL 非法: %q", v)
		}
		old := benchParallelOverride
		benchParallelOverride = x
		t.Cleanup(func() { benchParallelOverride = old })
	}
	if v := os.Getenv("STARFILESYNC_BENCH_FLUSH_EVERY"); v != "" { // 仅用于分项对比；0 表示不中途 Flush
		x, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			t.Fatalf("STARFILESYNC_BENCH_FLUSH_EVERY 非法: %q", v)
		}
		old := flushEveryFiles
		flushEveryFiles = x
		t.Cleanup(func() { flushEveryFiles = old })
	}
	n := benchFiles(t)
	src := t.TempDir()
	for d := 0; d < 1000; d++ {
		if err := os.MkdirAll(filepath.Join(src, fmt.Sprintf("d%04d", d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Now()
	ids := make([]int, n)
	for i := range ids {
		ids[i] = i
	}
	size := forEachParallel(t, ids, func(i int) (int64, error) { return genFile(src, i, 0) })
	t.Logf("生成 %d 个文件, %.1f MiB, 耗时 %v", n, float64(size)/(1<<20), time.Since(t0))

	m := newManager(t)
	tk := task(src)

	type phase struct {
		dur        time.Duration
		base, peak uint64
		hwmKB      string
	}
	profPath := os.Getenv("STARFILESYNC_BENCH_PROFILE") // 首次备份阶段最新的堆剖面写到这里
	measure := func(name string, saveProfile bool) phase {
		// 阶段前清理上一阶段/数据生成的垃圾，并重置 VmHWM。
		runtime.GC()
		debug.FreeOSMemory()
		_ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0o200)
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		base := ms.HeapInuse
		var peak uint64
		var prof []byte
		sample := func() {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapInuse > peak {
				peak = m.HeapInuse
				if saveProfile && peak > 512<<20 {
					var b bytes.Buffer
					if pprof.WriteHeapProfile(&b) == nil {
						prof = b.Bytes()
					}
				}
			}
		}
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			for {
				sample()
				select {
				case <-stop:
					return
				case <-tick.C:
				}
			}
		}()
		start := time.Now()
		res := Run(context.Background(), m, tk, testRepo, nil)
		el := time.Since(start)
		close(stop)
		<-done
		sample() // Run 返回后补一次采样
		if res.Err != nil || res.Status != "success" {
			t.Fatalf("%s: status=%s err=%v errors=%d", name, res.Status, res.Err, res.ErrorCount)
		}
		if profPath != "" && len(prof) > 0 {
			if err := os.WriteFile(profPath, prof, 0o644); err != nil {
				t.Logf("写堆剖面失败: %v", err)
			}
		}
		p := phase{dur: el, base: base, peak: peak, hwmKB: vmHWM()}
		t.Logf("%s: 耗时 %v, 文件 %d, 基线 HeapInuse %.1f MiB, 峰值 %.1f MiB, 增量 %.1f MiB, VmHWM %s",
			name, el, res.Files, mib(base), mib(peak), mib(peak-min(base, peak)), p.hwmKB)
		return p
	}

	t.Logf("GOMAXPROCS=%d NumCPU=%d 上传并行度=%d 中途 Flush 间隔=%d 文件 内存上限=%d MiB",
		runtime.GOMAXPROCS(0), runtime.NumCPU(), parallelUploads(), flushEveryFiles, debug.SetMemoryLimit(-1)>>20)
	first := measure("首次备份", true)
	rescan := measure("无变化重扫", false)

	var changed []int
	for i := 0; i < n; i += 1000 {
		changed = append(changed, i)
	}
	forEachParallel(t, changed, func(i int) (int64, error) { return genFile(src, i, 1) })
	inc := measure(fmt.Sprintf("修改 %d 个文件(0.1%%)后增量", len(changed)), false)

	t.Logf("汇总: files=%d bytes=%d", n, size)
	for name, p := range map[string]phase{"first": first, "rescan": rescan, "inc": inc} {
		if d := p.peak - min(p.base, p.peak); d >= 1<<30 {
			t.Errorf("%s: HeapInuse 峰值增量 %.1f MiB 不小于 1GiB", name, mib(d))
		}
	}
	if rescan.dur >= first.dur*30/100 {
		t.Errorf("无变化重扫 %v 不小于首次 %v 的 30%%", rescan.dur, first.dur)
	}
}

func mib(b uint64) float64 { return float64(b) / (1 << 20) }
