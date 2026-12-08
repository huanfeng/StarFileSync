//go:build bench

package backup

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func benchFiles(t *testing.T) int {
	n := 100000
	if v := os.Getenv("WFS_BENCH_FILES"); v != "" {
		x, err := strconv.Atoi(v)
		if err != nil || x <= 0 {
			t.Fatalf("WFS_BENCH_FILES 非法: %q", v)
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
			for i := range ch {
				n, err := fn(i)
				if err != nil {
					t.Error(err)
					return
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

	measure := func(name string) (time.Duration, uint64) {
		var peak uint64
		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			tick := time.NewTicker(200 * time.Millisecond)
			defer tick.Stop()
			var ms runtime.MemStats
			for {
				runtime.ReadMemStats(&ms)
				if ms.HeapInuse > peak {
					peak = ms.HeapInuse
				}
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
		if res.Err != nil || res.Status != "success" {
			t.Fatalf("%s: status=%s err=%v errors=%d", name, res.Status, res.Err, res.ErrorCount)
		}
		t.Logf("%s: 耗时 %v, 文件 %d, 字节 %d, 峰值 HeapInuse %.1f MiB", name, el, res.Files, res.Bytes, float64(peak)/(1<<20))
		return el, peak
	}

	first, p1 := measure("首次备份")
	rescan, p2 := measure("无变化重扫")

	var changed []int
	for i := 0; i < n; i += 1000 {
		changed = append(changed, i)
	}
	forEachParallel(t, changed, func(i int) (int64, error) { return genFile(src, i, 1) })
	inc, p3 := measure(fmt.Sprintf("修改 %d 个文件(0.1%%)后增量", len(changed)))

	peak := max(p1, p2, p3)
	t.Logf("汇总: files=%d bytes=%d first=%v rescan=%v inc=%v peakHeapInuse=%.1fMiB VmHWM=%s",
		n, size, first, rescan, inc, float64(peak)/(1<<20), vmHWM())

	if rescan >= first*30/100 {
		t.Errorf("无变化重扫 %v 不小于首次 %v 的 30%%", rescan, first)
	}
	if peak >= 1<<30 {
		t.Errorf("HeapInuse 峰值 %d 不小于 1GiB", peak)
	}
}
