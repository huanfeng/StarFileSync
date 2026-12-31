package mirror

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

func localEp(id, dir string) endpoint.Endpoint {
	return endpoint.Endpoint{ID: id, Name: id, Kind: endpoint.KindLocal, Path: dir}
}

func TestMirror_BlocksMassChanges(t *testing.T) {
	f := newFixture(t)
	f.options.ChangeRatio = 0.3
	writeN(t, f.srcDir, 100)
	writeFile(t, f.srcDir, "sub/keep.txt", "keep")
	if r := f.run(); r.Status != StatusSuccess {
		t.Fatalf("首次镜像全是新增，不应拦截：%+v", r)
	}
	// 改写 60 个、新增 80 个：只有改写计入
	for i := range 60 {
		writeFile(t, f.srcDir, fmt.Sprintf("d/f%03d.txt", i), fmt.Sprintf("encrypted!!-%d", i))
	}
	for i := range 80 {
		writeFile(t, f.srcDir, fmt.Sprintf("new/%d.txt", i), "n")
	}
	r := f.run()
	if r.Status != StatusBlocked || r.PlannedChanges != 60 || r.PlannedDeletes != 0 || r.DestFiles != 101 {
		t.Fatalf("应拦截改写，得到 %+v", r)
	}
	if !strings.Contains(r.Message, "计划改写 60 个文件") {
		t.Errorf("消息 %q", r.Message)
	}
	if s, _ := readFile(t, f.dstDir, "d/f000.txt"); s != "content-0" {
		t.Errorf("拦截后目标被改动：%q", s)
	}

	// 确认后执行。D=0 时删除仍有上限：确认之后源里又少了一批文件，不能一起删掉。
	f.options.SkipGuard, f.options.ApprovedDeletes = true, 0
	for i := 60; i < 100; i++ {
		os.Remove(filepath.Join(f.srcDir, "d", fmt.Sprintf("f%03d.txt", i)))
	}
	if r := f.run(); r.Status != StatusFailed || r.Deleted != 0 || !strings.Contains(r.Message, "已确认 0 个") {
		t.Fatalf("删除超过确认数量时应中止，得到 %+v", r)
	}
	for i := 60; i < 100; i++ {
		writeFile(t, f.srcDir, fmt.Sprintf("d/f%03d.txt", i), "back")
	}
	if r := f.run(); r.Status != StatusSuccess {
		t.Fatalf("确认后应执行，得到 %+v", r)
	}
	if s, _ := readFile(t, f.dstDir, "d/f000.txt"); s != "encrypted!!-0" {
		t.Errorf("确认后未更新：%q", s)
	}
}

func TestMirror_ChangeGuardThresholds(t *testing.T) {
	for _, c := range []struct {
		name    string
		ratio   float64
		changed int
		status  string
	}{
		{"未超过最少文件数", 0.3, 50, StatusSuccess},
		{"未超过比例", 0.7, 60, StatusSuccess},
		{"比例为 1 时关闭", 1, 100, StatusSuccess},
		{"两项都超过", 0.5, 60, StatusBlocked},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			f.options.ChangeRatio = c.ratio
			writeN(t, f.srcDir, 100)
			f.run()
			for i := range c.changed {
				writeFile(t, f.srcDir, fmt.Sprintf("d/f%03d.txt", i), "a very different content")
			}
			if r := f.run(); r.Status != c.status {
				t.Errorf("得到 %s（%s），应为 %s", r.Status, r.Message, c.status)
			}
		})
	}
}

func TestRestoreTrash(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	old := time.Date(2025, 1, 2, 3, 4, 5, 0, time.Local)
	for _, p := range []string{"文档/a.txt", "文档/深/b.txt", "c.txt"} {
		writeFile(t, f.srcDir, p, "old "+p)
		if err := os.Chtimes(filepath.Join(f.srcDir, p), old, old); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, f.srcDir, "keep.txt", "keep")
	f.run()
	os.RemoveAll(filepath.Join(f.srcDir, "文档"))
	writeFile(t, f.srcDir, "c.txt", "bad")
	if r := f.run(); r.Status != StatusSuccess {
		t.Fatalf("%+v", r)
	}
	const day = "2026-12-08"
	src := localEp("src-ep", f.srcDir)
	restore := func(rel string, to endpoint.Endpoint, overwrite bool) (RestoreResult, error) {
		return RestoreTrash(context.Background(), f.dstEp, "", day, rel, to, "", overwrite)
	}

	// 目录：保持路径与修改时间
	r, err := restore("文档", src, false)
	if err != nil || r.Files != 2 || r.Failed != 0 {
		t.Fatalf("%+v err=%v", r, err)
	}
	if s, _ := readFile(t, f.srcDir, "文档/深/b.txt"); s != "old 文档/深/b.txt" {
		t.Errorf("内容 %q", s)
	}
	if st, err := os.Stat(filepath.Join(f.srcDir, "文档", "a.txt")); err != nil || !st.ModTime().Equal(old) {
		t.Errorf("修改时间未保留：%v %v", st, err)
	}
	// 单个文件：默认不覆盖
	if r, err := restore("c.txt", src, false); err != nil || r.Files != 0 || r.Skipped != 1 {
		t.Fatalf("%+v err=%v", r, err)
	}
	if s, _ := readFile(t, f.srcDir, "c.txt"); s != "bad" {
		t.Errorf("未要求覆盖却改了文件：%q", s)
	}
	if r, err := restore("c.txt", src, true); err != nil || r.Files != 1 {
		t.Fatalf("%+v err=%v", r, err)
	}
	if s, _ := readFile(t, f.srcDir, "c.txt"); s != "old c.txt" {
		t.Errorf("覆盖后 %q", s)
	}
	// 当天全部，还原到别的目录
	other := t.TempDir()
	if r, err := restore("", localEp("other", other), false); err != nil || r.Files != 3 {
		t.Fatalf("%+v err=%v", r, err)
	}
	// 还原到源目录后再镜像：文件回到目标，不会再次被移走
	if r := f.run(); r.Status != StatusSuccess || r.Deleted != 0 {
		t.Fatalf("%+v", r)
	}
	if s, _ := readFile(t, f.dstDir, "文档/a.txt"); s != "old 文档/a.txt" {
		t.Errorf("还原后的镜像 %q", s)
	}

	for _, c := range [][2]string{{"2026-12-07", ""}, {day, "没有"}, {"../..", ""}, {"", ""}} {
		if _, err := RestoreTrash(context.Background(), f.dstEp, "", c[0], c[1], src, "", false); !errors.Is(err, ErrTrashNotFound) {
			t.Errorf("day=%q rel=%q 得到 %v", c[0], c[1], err)
		}
	}
}

// 某个文件写不进去时其余文件照常还原，并报告失败的那个。
func TestRestoreTrash_PartialFailure(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.dstDir, TrashDir+"/2026-12-08/x/a.txt", "a")
	writeFile(t, f.dstDir, TrashDir+"/2026-12-08/b.txt", "b")
	writeFile(t, f.srcDir, "x", "这里是文件，不是目录")
	r, err := RestoreTrash(context.Background(), f.dstEp, "", "2026-12-08", "", localEp("s", f.srcDir), "", false)
	if err != nil || r.Files != 1 || r.Failed != 1 || !strings.Contains(r.FirstError, "x/a.txt") {
		t.Fatalf("%+v err=%v", r, err)
	}
}

// 同一天反复改写大量文件：回收站里已有同名旧版本，不能被当成大量删除而失败。
func TestMirror_RepeatedChangesSameDayWithTrash(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays, f.options.ChangeRatio = 30, 1
	for round := range 3 {
		for i := range 80 {
			writeFile(t, f.srcDir, fmt.Sprintf("d/%d.txt", i), strings.Repeat("x", round+1))
		}
		if r := f.run(); r.Status != StatusSuccess || r.Deleted != 0 {
			t.Fatalf("第 %d 轮：%+v", round+1, r)
		}
	}
	if s, _ := readFile(t, f.dstDir, TrashDir+"/2026-12-08/d/0.txt"); s != "xx" {
		t.Errorf("回收站 %q，应为最后一次被替换的版本", s)
	}
}

// 启用回收站时，确认之后源又少了更多文件：一个都不删就中止。
func TestMirror_DeleteCapWithTrash(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	writeN(t, f.dstDir, 100)
	writeFile(t, f.srcDir, "keep.txt", "k")
	f.options.SkipGuard, f.options.ApprovedDeletes = true, 20
	r := f.run()
	if r.Status != StatusFailed || r.Deleted != 0 || countFiles(t, f.dstDir) < 100 {
		t.Fatalf("%+v，目标剩 %d 个文件", r, countFiles(t, f.dstDir))
	}
	f.options.ApprovedDeletes = 100
	if r := f.run(); r.Status != StatusSuccess || r.Deleted != 100 {
		t.Fatalf("%+v", r)
	}
}
