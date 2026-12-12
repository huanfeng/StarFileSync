package mirror

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/accounting"
)

// maxFailedPaths 是一次镜像最多记录的出错路径数（同备份），超出部分只计数。
const maxFailedPaths = 200

// collectors 是 统计分组名 -> *errorCollector，由 syncOnce 登记与注销。
var collectors sync.Map

var installOnce sync.Once

// InstallErrorCapture 让 rclone 的日志经过错误捕获：ERROR 级、且 ctx 带有已登记统计分组的记录，
// 其出错对象与消息被记入该分组的收集器（镜像结果里的 FailedPaths 与首个错误由此而来）。
// 日志本身原样交给当前的 slog 默认 handler，输出格式不变。进程启动时调用一次；重复调用无效。
//
// rclone 在包初始化时缓存了 slog.Default()，之后的 slog.SetDefault 对它无效，
// 因此通过 fs.SetLogger 安装。未安装时镜像照常运行，只是失败时只有 rclone 的最终错误。
func InstallErrorCapture() {
	installOnce.Do(func() { fs.SetLogger(newCaptureHandler(slog.Default().Handler())) })
}

// captureHandler 包装另一个 handler：旁路捕获镜像的逐文件错误，日志照常交给 inner。
type captureHandler struct{ inner slog.Handler }

func newCaptureHandler(inner slog.Handler) slog.Handler { return &captureHandler{inner: inner} }

func (h *captureHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return l >= slog.LevelError || h.inner.Enabled(ctx, l)
}

func (h *captureHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelError {
		capture(ctx, r)
	}
	if !h.inner.Enabled(ctx, r.Level) {
		return nil
	}
	return h.inner.Handle(ctx, r)
}

func (h *captureHandler) WithAttrs(as []slog.Attr) slog.Handler {
	return &captureHandler{inner: h.inner.WithAttrs(as)}
}

func (h *captureHandler) WithGroup(name string) slog.Handler {
	return &captureHandler{inner: h.inner.WithGroup(name)}
}

// capture 把一条错误记录记入其统计分组的收集器（如果有）。
// rclone 的 *Ctx 日志把 ctx 传给 handler，统计分组随 ctx 而来；对象由 object/objectType 属性给出。
// 对象是 Fs（如「Local file system at …」）的记录不是某个文件的错误，不记路径。
func capture(ctx context.Context, r slog.Record) {
	group, ok := accounting.StatsGroupFromContext(ctx)
	if !ok {
		return
	}
	v, ok := collectors.Load(group)
	if !ok {
		return
	}
	var object, objectType string
	r.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "object":
			object = a.Value.String()
		case "objectType":
			objectType = a.Value.String()
		}
		return true
	})
	if object == "" || strings.HasSuffix(objectType, ".Fs") {
		return
	}
	v.(*errorCollector).add(object, r.Message)
}

// errorCollector 收集一次 sync 尝试中出错的对象：最多 maxFailedPaths 个不重复路径，以及第一个错误。
type errorCollector struct {
	mu    sync.Mutex
	paths []string
	first string
}

func (c *errorCollector) add(path, msg string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.first == "" {
		c.first = path + ": " + msg
	}
	if len(c.paths) < maxFailedPaths && !slices.Contains(c.paths, path) {
		c.paths = append(c.paths, path)
	}
}

// result 返回收集到的路径与第一个错误（"<路径>: <消息>"，没有则为空）。
func (c *errorCollector) result() (paths []string, first string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.paths), c.first
}

// registerCollector 为统计分组登记一个收集器，返回注销函数。
func registerCollector(group string) (*errorCollector, func()) {
	c := &errorCollector{}
	collectors.Store(group, c)
	return c, func() { collectors.Delete(group) }
}
