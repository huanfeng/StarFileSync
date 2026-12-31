package backup

import (
	"context"
	"fmt"
	"runtime"
	"time"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/blob"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/snapshotfs"

	"github.com/huanfeng/starfilesync/internal/repomgr"
)

// VerifyReadPercent 是定期校验时完整读取并核对内容的文件比例（其余只核对索引与数据块是否存在）。
const VerifyReadPercent = 5

// verifyMaxErrors 是校验提前结束前允许的错误数。
const verifyMaxErrors = 20

// VerifyResult 是一次仓库完整性校验的结果。
type VerifyResult struct {
	Snapshots int
	Files     int64 // 核对的对象数（文件与目录，跨快照去重）
	ReadFiles int64 // 其中完整读取的文件数
	ReadBytes int64
	Errors    []string // 发现的损坏；为空表示通过
	Elapsed   time.Duration
}

// Verify 校验仓库 repoID：遍历全部快照的目录树，确认每个文件引用的数据块都在，并随机完整读取
// readPercent% 的文件（解密并核对哈希，可发现静默损坏）。只读，不修改仓库。
//
// 返回的 err 表示校验没能做完（连不上仓库、被取消）；发现损坏放在 VerifyResult.Errors，err 为 nil。
func Verify(ctx context.Context, m *repomgr.Manager, repoID string, readPercent float64) (VerifyResult, error) {
	start := time.Now()
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("verify: %w", err)
	}
	defer rep.Close(ctx) //nolint:errcheck

	ids, err := snapshot.ListSnapshotManifests(ctx, rep, nil, nil)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("verify: list snapshots: %w", err)
	}
	mans, err := snapshot.LoadSnapshots(ctx, rep, ids)
	if err != nil {
		return VerifyResult{}, fmt.Errorf("verify: load snapshots: %w", err)
	}
	opts := snapshotfs.VerifierOptions{
		VerifyFilesPercent: readPercent,
		Parallelism:        min(runtime.NumCPU(), maxParallelUploads),
		MaxErrors:          verifyMaxErrors,
	}
	if dr, ok := rep.(repo.DirectRepository); ok {
		if opts.BlobMap, err = blob.ReadBlobMap(ctx, dr.BlobReader()); err != nil {
			return VerifyResult{}, fmt.Errorf("verify: list blobs: %w", err)
		}
	}

	res := VerifyResult{}
	v := snapshotfs.NewVerifier(ctx, rep, opts)
	vr, verr := v.InParallel(ctx, func(tw *snapshotfs.TreeWalker) error {
		for _, man := range mans {
			if err := ctx.Err(); err != nil {
				return err
			}
			if man.RootEntry == nil {
				continue
			}
			root, err := snapshotfs.SnapshotRoot(rep, man)
			if err != nil {
				return fmt.Errorf("open snapshot %s: %w", man.ID, err)
			}
			res.Snapshots++
			// 错误由 tw 汇总，这里不中断，继续检查其余快照。
			_ = tw.Process(ctx, root, man.Source.Path+"@"+man.StartTime.ToTime().Local().Format("2006-01-02 15:04"))
		}
		return nil
	})
	if ctx.Err() != nil {
		return VerifyResult{}, fmt.Errorf("verify: %w", ctx.Err())
	}
	res.Files, res.ReadFiles, res.ReadBytes = vr.Stats.ProcessedObjectCount, vr.Stats.ReadFileCount, vr.Stats.ReadBytes
	res.Errors, res.Elapsed = vr.ErrorStrings, time.Since(start)
	if verr != nil && len(res.Errors) == 0 {
		res.Errors = []string{verr.Error()}
	}
	return res, nil
}
