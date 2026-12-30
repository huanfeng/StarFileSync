// Package repomgr 管理 kopia 仓库：创建、连接已有仓库、打开、断开。
//
// 数据安全约束：任何代码路径都不会重新初始化或覆盖已有仓库，也不会删除远端数据。
// 每个仓库的 kopia 配置文件位于 RepoConfigDir()/<repoID>.config，缓存位于
// RepoConfigDir()/<repoID>.cache；配置文件里只有端点 ID 与子路径，不含凭据。
package repomgr

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/blob"
	"github.com/kopia/kopia/repo/content"
	"github.com/kopia/kopia/repo/maintenance"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/store"
)

// ErrRepoExists 表示目标位置已经有 kopia 仓库；应改用 Connect。
var ErrRepoExists = errors.New("repository already exists at target; use connect")

const (
	// kopiaUsername 是所有快照记录的用户名（全局约束）。
	kopiaUsername = "starfilesync"
	// defaultHostname 用于节点名为空的情况。
	defaultHostname = "starfilesync"

	// 本地缓存上限（软限制）。
	contentCacheBytes  = 1 << 30
	metadataCacheBytes = 1 << 30

	// zstd 压缩的最小文件大小。
	compressMinSize = 4096
)

// neverCompress 是已压缩格式的扩展名，按扩展名跳过压缩。
var neverCompress = []string{
	".zip", ".7z", ".rar", ".gz", ".xz", ".zst", ".bz2",
	".jpg", ".jpeg", ".png", ".webp", ".heic",
	".mp4", ".mkv", ".mov", ".avi",
	".mp3", ".flac", ".aac", ".ogg",
	".pdf", ".docx", ".xlsx", ".pptx", ".apk", ".iso",
}

// Manager 管理 kopia 仓库的本地连接。
type Manager struct {
	cfg config.Config
	st  *store.Store

	nodeMu   sync.RWMutex
	nodeName string // 当前节点名；运行期可由设置页修改
}

// New 创建 Manager。调用前进程内须已调用 blobstore.Register。
func New(cfg config.Config, st *store.Store) *Manager {
	return &Manager{cfg: cfg, st: st, nodeName: cfg.NodeName}
}

// SetNodeName 更新节点名；之后新建/连接的仓库使用新名（已连接的不受影响）。并发安全。
func (m *Manager) SetNodeName(name string) {
	m.nodeMu.Lock()
	defer m.nodeMu.Unlock()
	m.nodeName = name
}

func (m *Manager) currentNodeName() string {
	m.nodeMu.RLock()
	defer m.nodeMu.RUnlock()
	return m.nodeName
}

// DefaultGlobalPolicy 返回新仓库写入的全局策略。
//
// 备份默认永久保留（裁定 R8）：KeepLatest 设为 math.MaxInt32，其余 Keep* 显式设为 0。
// 显式值会覆盖 kopia 内置的默认保留规则（latest 10 / daily 7 …），因此即使用户直接用官方
// kopia CLI 执行 snapshot create（会自动 expire），也不会删除任何快照。
// starfilesync 不依赖此全局策略保护自己的快照：每次备份前都把任务保留设置写成源目录级策略
// （未设置时为显式永久保留，见 backup.taskRetention），因此连接 kopia CLI 建的仓库也安全。
func DefaultGlobalPolicy() *policy.Policy {
	return &policy.Policy{
		RetentionPolicy: policy.RetentionPolicy{
			KeepLatest:  optInt(math.MaxInt32),
			KeepHourly:  optInt(0),
			KeepDaily:   optInt(0),
			KeepWeekly:  optInt(0),
			KeepMonthly: optInt(0),
			KeepAnnual:  optInt(0),
		},
		ErrorHandlingPolicy: policy.ErrorHandlingPolicy{
			IgnoreFileErrors: policy.NewOptionalBool(true),
		},
		CompressionPolicy: policy.CompressionPolicy{
			CompressorName: "zstd",
			MinSize:        compressMinSize,
			NeverCompress:  append([]string(nil), neverCompress...),
		},
	}
}

func optInt(v int) *policy.OptionalInt {
	o := policy.OptionalInt(v)
	return &o
}

// Create 在 r 指定的端点/子路径上初始化新仓库，连接、写入默认全局策略与维护参数（属主 starfilesync@<节点名>）并保存到 store（Maintainer=true）。
// r.ID 为空时自动生成。目标已有仓库时返回 ErrRepoExists，且不改动目标的任何数据。
//
// 初始化成功但后续步骤失败时，不删除远端数据（只清理本地配置），返回错误；用户可稍后用 Connect 连接。
func (m *Manager) Create(ctx context.Context, r store.Repo) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if err := m.checkNew(ctx, r); err != nil {
		return err
	}
	e, err := m.st.GetEndpoint(ctx, r.EndpointID)
	if err != nil {
		return fmt.Errorf("repomgr: get endpoint %q: %w", r.EndpointID, err)
	}

	// 先确保目标目录 / bucket 存在（kopia 原生 s3 后端不会建 bucket）。
	f, err := endpoint.NewFs(ctx, e, r.SubPath)
	if err != nil {
		return fmt.Errorf("repomgr: %w", err)
	}
	if err := f.Mkdir(ctx, ""); err != nil {
		return fmt.Errorf("repomgr: create target directory on endpoint %q: %w", e.Name, err)
	}

	st, err := m.storage(ctx, r, true)
	if err != nil {
		return err
	}
	defer st.Close(ctx)

	// Initialize 自身先检查格式 blob，已存在则返回 ErrAlreadyInitialized，不写任何东西。
	if err := repo.Initialize(ctx, st, &repo.NewRepositoryOptions{}, r.Password); err != nil {
		if errors.Is(err, repo.ErrAlreadyInitialized) {
			return fmt.Errorf("repomgr: endpoint %q path %q: %w", e.Name, r.SubPath, ErrRepoExists)
		}
		return fmt.Errorf("repomgr: initialize repository: %w", err)
	}

	cfgFile := m.configFile(r.ID)
	if err := m.connect(ctx, cfgFile, st, r); err != nil {
		return fmt.Errorf("repomgr: repository initialized but connect failed (remote data kept; use connect): %w", err)
	}
	if err := m.writeRepoDefaults(ctx, cfgFile, r.Password); err != nil {
		m.dropLocalConfig(ctx, r.ID)
		return fmt.Errorf("repomgr: repository initialized but writing default policy/maintenance params failed (remote data kept): %w", err)
	}
	r.Maintainer = true
	if err := m.st.PutRepo(ctx, r); err != nil {
		m.dropLocalConfig(ctx, r.ID)
		return fmt.Errorf("repomgr: repository initialized but saving it failed (remote data kept; use connect): %w", err)
	}
	return nil
}

// Connect 连接已存在的仓库（用密码校验）并保存到 store。不在目标位置创建任何东西。
// 失败时不留下配置文件，也不写 store。
func (m *Manager) Connect(ctx context.Context, r store.Repo) error {
	if r.ID == "" {
		r.ID = uuid.NewString()
	}
	if err := m.checkNew(ctx, r); err != nil {
		return err
	}
	st, err := m.storage(ctx, r, false)
	if err != nil {
		return err
	}
	defer st.Close(ctx)

	// repo.Connect 打开失败（如密码错误）时会自行删除刚写的配置文件和缓存。
	if err := m.connect(ctx, m.configFile(r.ID), st, r); err != nil {
		return fmt.Errorf("repomgr: connect: %w", err)
	}
	if err := m.st.PutRepo(ctx, r); err != nil {
		m.dropLocalConfig(ctx, r.ID)
		return fmt.Errorf("repomgr: save repository: %w", err)
	}
	return nil
}

// Open 打开已连接的仓库。调用方负责 Close。
func (m *Manager) Open(ctx context.Context, repoID string) (repo.Repository, error) {
	if err := validateID(repoID); err != nil {
		return nil, err
	}
	r, err := m.st.GetRepo(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("repomgr: get repository %q: %w", repoID, err)
	}
	rep, err := repo.Open(ctx, m.configFile(r.ID), r.Password, &repo.Options{})
	if err != nil {
		return nil, fmt.Errorf("repomgr: open repository %q: %w", r.Name, err)
	}
	return rep, nil
}

// Endpoint 返回 store 中 id 对应的端点（含凭据），供备份打开远端源使用。
func (m *Manager) Endpoint(ctx context.Context, id string) (endpoint.Endpoint, error) {
	e, err := m.st.GetEndpoint(ctx, id)
	if err != nil {
		return e, fmt.Errorf("repomgr: get endpoint %q: %w", id, err)
	}
	return e, nil
}

// Disconnect 删除仓库在本机的记录、kopia 配置文件和缓存，绝不删除远端数据。
// 仓库仍被任务引用时返回 store.ErrInUse，什么也不删。
func (m *Manager) Disconnect(ctx context.Context, repoID string) error {
	if err := validateID(repoID); err != nil {
		return err
	}
	if err := m.st.DeleteRepo(ctx, repoID); err != nil {
		return fmt.Errorf("repomgr: remove repository %q: %w", repoID, err)
	}
	cfgFile := m.configFile(repoID)
	if err := repo.Disconnect(ctx, cfgFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("repomgr: remove local config of %q: %w", repoID, err)
	}
	if err := os.RemoveAll(m.cacheDir(repoID)); err != nil {
		return fmt.Errorf("repomgr: remove cache of %q: %w", repoID, err)
	}
	return nil
}

// checkNew 校验要创建/连接的仓库参数，并拒绝覆盖本机已有的仓库记录或配置文件。
func (m *Manager) checkNew(ctx context.Context, r store.Repo) error {
	if err := validateID(r.ID); err != nil {
		return err
	}
	if r.Password == "" {
		return errors.New("repomgr: repository password is required")
	}
	if r.EndpointID == "" {
		return errors.New("repomgr: endpoint is required")
	}
	if _, err := m.st.GetRepo(ctx, r.ID); err == nil {
		return fmt.Errorf("repomgr: repository id %q is already in use", r.ID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("repomgr: check repository %q: %w", r.ID, err)
	}
	if err := os.MkdirAll(m.repoDir(), 0o700); err != nil {
		return fmt.Errorf("repomgr: create repo config dir: %w", err)
	}
	if _, err := os.Stat(m.configFile(r.ID)); err == nil {
		return fmt.Errorf("repomgr: config file for repository %q already exists", r.ID)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("repomgr: check config file: %w", err)
	}
	return nil
}

// validateID 保证仓库 ID 可安全用作文件名（防止路径穿越到配置目录之外）。
func validateID(id string) error {
	if id == "" || len(id) > 128 {
		return fmt.Errorf("repomgr: invalid repository id %q", id)
	}
	for _, c := range id {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
		if !ok {
			return fmt.Errorf("repomgr: invalid repository id %q", id)
		}
	}
	return nil
}

func (m *Manager) storage(ctx context.Context, r store.Repo, isCreate bool) (blob.Storage, error) {
	st, err := blobstore.New(ctx, &blobstore.Options{EndpointID: r.EndpointID, SubPath: r.SubPath}, isCreate)
	if err != nil {
		return nil, fmt.Errorf("repomgr: open storage: %w", err)
	}
	return st, nil
}

func (m *Manager) connect(ctx context.Context, cfgFile string, st blob.Storage, r store.Repo) error {
	host := m.currentNodeName()
	if host == "" {
		host = defaultHostname
	}
	//nolint:wrapcheck // 调用方包装
	return repo.Connect(ctx, cfgFile, st, r.Password, &repo.ConnectOptions{
		ClientOptions: repo.ClientOptions{
			Hostname:    host,
			Username:    kopiaUsername,
			Description: r.Name,
		},
		CachingOptions: content.CachingOptions{
			CacheDirectory:         m.cacheDir(r.ID),
			ContentCacheSizeBytes:  contentCacheBytes,
			MetadataCacheSizeBytes: metadataCacheBytes,
		},
	})
}

func (m *Manager) writeRepoDefaults(ctx context.Context, cfgFile, password string) error {
	rep, err := repo.Open(ctx, cfgFile, password, &repo.Options{})
	if err != nil {
		return err //nolint:wrapcheck
	}
	defer rep.Close(ctx)
	//nolint:wrapcheck
	return repo.WriteSession(ctx, rep, repo.WriteSessionOptions{Purpose: "starfilesync:init-repository"},
		func(ctx context.Context, w repo.RepositoryWriter) error {
			if err := policy.SetPolicy(ctx, w, policy.GlobalPolicySourceInfo, DefaultGlobalPolicy()); err != nil {
				return fmt.Errorf("set global policy: %w", err)
			}
			// 与 `kopia repo create` 相同：维护属主设为本客户端（starfilesync@<节点名>）。
			// 属主为空时 kopia 自动维护会静默跳过；已有维护参数时官方 CLI 也不会改写属主。
			p := maintenance.DefaultParams()
			p.Owner = w.ClientOptions().UsernameAtHost()
			if err := maintenance.SetParams(ctx, w, &p); err != nil {
				return fmt.Errorf("set maintenance params: %w", err)
			}
			return nil
		})
}

// GlobalRetentionIsForever 报告仓库全局策略（叠加 kopia 内置默认保留后）是否永久保留。
//
// starfilesync 创建的仓库总是 true；kopia CLI 创建、或用户用 CLI 改过全局策略的仓库可能是 false。
// 为 false 时 starfilesync 任务仍按任务设置保留（每次运行前写入源目录级策略），但其他来源会按全局策略过期。
func (m *Manager) GlobalRetentionIsForever(ctx context.Context, repoID string) (bool, error) {
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		return false, err
	}
	defer rep.Close(ctx) //nolint:errcheck

	global := &policy.Policy{}
	p, err := policy.GetDefinedPolicy(ctx, rep, policy.GlobalPolicySourceInfo)
	switch {
	case err == nil:
		global = p
	case !errors.Is(err, policy.ErrPolicyNotFound):
		return false, fmt.Errorf("repomgr: load global policy: %w", err)
	}
	eff, _ := policy.MergePolicies([]*policy.Policy{global}, policy.GlobalPolicySourceInfo)
	keepLatest := eff.RetentionPolicy.EffectiveKeepLatest()
	return keepLatest != nil && int(*keepLatest) >= math.MaxInt32, nil
}

// dropLocalConfig 只删除本机配置文件与缓存（用于失败回滚），不触碰远端。
func (m *Manager) dropLocalConfig(ctx context.Context, repoID string) {
	_ = repo.Disconnect(ctx, m.configFile(repoID))
	_ = os.RemoveAll(m.cacheDir(repoID))
}

// repoDir 返回仓库配置目录的绝对路径（kopia 拒绝删除相对路径的缓存目录）。
func (m *Manager) repoDir() string {
	d := m.cfg.RepoConfigDir()
	if abs, err := filepath.Abs(d); err == nil {
		return abs
	}
	return d
}

func (m *Manager) configFile(repoID string) string {
	return filepath.Join(m.repoDir(), repoID+".config")
}

func (m *Manager) cacheDir(repoID string) string {
	return filepath.Join(m.repoDir(), repoID+".cache")
}
