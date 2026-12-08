package mirror

import (
	"log/slog"
	"strings"
)

// gitignoreToRclone 把任务的 gitignore 风格排除规则（与备份路径的 kopia 忽略规则同义）
// 翻译成 rclone 过滤规则。
//
// 两者的差别：rclone 中不以 "/" 结尾、也不含 "**" 的规则只匹配文件，gitignore 中同样的规则
// 却同时匹配目录（并排除其下全部内容）；gitignore 中含 "/" 的规则相对源根锚定，rclone 则
// 在任意层级匹配。翻译规则：
//   - 去掉首尾空白，跳过空行和 "#" 注释；
//   - "!" 否定规则无法表达，跳过并记一条警告（结果是多排除，不会误删）；
//   - 开头的 "**/" 去掉（gitignore 中等价于任意层级匹配）；
//   - 去掉一个结尾的 "/"，并记住它（只匹配目录）；
//   - 余下部分含 "/" 且不以 "/" 开头时补 "/"，使其相对源根锚定；
//   - 原来以 "/" 结尾的只输出 p+"/"，否则同时输出 p（文件）和 p+"/"（目录）。
func gitignoreToRclone(patterns []string) []string {
	var out []string
	for _, raw := range patterns {
		p := strings.TrimSpace(raw)
		if p == "" || strings.HasPrefix(p, "#") {
			continue
		}
		if strings.HasPrefix(p, "!") {
			slog.Warn("mirror: negated exclude rule is not supported, ignored", "rule", p)
			continue
		}
		dirOnly := strings.HasSuffix(p, "/")
		p = strings.TrimSuffix(p, "/")
		if rest, ok := strings.CutPrefix(p, "**/"); ok && !strings.Contains(rest, "/") {
			p = rest
		}
		if p == "" {
			continue
		}
		if strings.Contains(p, "/") && !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		if dirOnly {
			out = append(out, p+"/")
		} else {
			out = append(out, p, p+"/")
		}
	}
	return out
}
