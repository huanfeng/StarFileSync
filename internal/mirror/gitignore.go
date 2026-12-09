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
		// "**/x" 去掉前缀即任意层级；"**/a/b" 余下部分自身含 "/"，需同时给出锚定到根的
		// "/a/b" 和任意深度的 "/**/a/b"（rclone 的 "/**/" 不匹配根下的直接子项）。
		cands := []string{p}
		if rest, ok := strings.CutPrefix(p, "**/"); ok {
			if strings.Contains(rest, "/") {
				cands = []string{"/" + strings.TrimPrefix(rest, "/"), "/**/" + strings.TrimPrefix(rest, "/")}
			} else {
				cands = []string{rest}
			}
		}
		for _, c := range cands {
			if c == "" {
				continue
			}
			if strings.Contains(c, "/") && !strings.HasPrefix(c, "/") {
				c = "/" + c
			}
			if dirOnly {
				out = append(out, c+"/")
			} else {
				out = append(out, c, c+"/")
			}
		}
	}
	return out
}
