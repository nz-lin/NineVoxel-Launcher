// 本文件提供清单核验专用的快速路径解析。
//
// 为什么不能继续逐文件调用 artifact.ResolveInsideRoot：该函数是写盘入口的
// 统一安全边界，会为每个目标逐级 EvalSymlinks。清单核验一次要检查数千个
// 资源对象，实测每个文件都重新解析所有祖先目录会把 0.4 秒的 stat 循环放大到
// 十多秒。核验只需要确认「清单路径仍在根内且不是逃逸的符号链接」，因此本
// 文件把根目录规范化与父目录解析各做一次并缓存，常规文件只做一次 Lstat；
// 遇到真实符号链接或无法解析的父目录时仍回退到原有的慢速安全解析。

package core

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// manifestPathResolver 缓存根目录规范形态与已解析的父目录。
type manifestPathResolver struct {
	// root 为调用方传入的根目录（已 Clean），保留原拼写用于拼接返回路径。
	root string
	// rootReal 为根目录经 EvalSymlinks 后的真实路径，用于边界判断。
	rootReal string
	// parentReal 缓存「父目录绝对路径 → 已解析真实路径」。
	parentReal map[string]string
}

func newManifestPathResolver(root string) *manifestPathResolver {
	clean := filepath.Clean(root)
	real := clean
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		real = filepath.Clean(resolved)
	}
	return &manifestPathResolver{
		root:       clean,
		rootReal:   real,
		parentReal: make(map[string]string),
	}
}

// parentKey 让 Windows 上大小写不同的同一目录共享缓存。
func parentKey(parent string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(parent)
	}
	return parent
}

// stat 返回清单文件的信息。
//
// 返回的错误分两类：pathErr 表示路径校验或真实路径解析失败（与原有
// ResolveInsideRoot 的语义一致）；statErr 为 os.Lstat/os.Stat 的原始错误，
// 调用方据此区分「缺失」与「大小不符」。常规文件路径只调用一次 Lstat。
func (r *manifestPathResolver) stat(rel string) (info os.FileInfo, pathErr error, statErr error) {
	joined := filepath.Join(r.root, filepath.FromSlash(rel))
	if boundaryErr := artifact.EnsureWithinRoot(r.root, joined); boundaryErr != nil {
		return nil, boundaryErr, nil
	}
	parent := filepath.Dir(joined)
	realParent, cached := r.parentReal[parentKey(parent)]
	if !cached {
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil {
			// 父目录缺失或含无法解析的链接：回退到完整安全解析，保持与旧实现
			// 相同的「缺失 / 越界报错」判定；健康核心不会走到这个分支。
			absolute, slowErr := artifact.ResolveInsideRoot(r.root, rel)
			if slowErr != nil {
				return nil, slowErr, nil
			}
			statInfo, statErr := os.Stat(absolute)
			return statInfo, nil, statErr
		}
		realParent = filepath.Clean(resolved)
		r.parentReal[parentKey(parent)] = realParent
	}
	if boundaryErr := artifact.EnsureWithinRoot(r.rootReal, realParent); boundaryErr != nil {
		return nil, boundaryErr, nil
	}

	statInfo, err := os.Lstat(joined)
	if err != nil {
		return nil, nil, err
	}
	if statInfo.Mode()&os.ModeSymlink != 0 {
		// 文件本身是符号链接：沿用完整解析判断目标是否仍在根内。
		absolute, slowErr := artifact.ResolveInsideRoot(r.root, rel)
		if slowErr != nil {
			return nil, slowErr, nil
		}
		resolvedInfo, statErr := os.Stat(absolute)
		return resolvedInfo, nil, statErr
	}
	return statInfo, nil, nil
}
