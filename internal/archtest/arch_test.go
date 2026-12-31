// Package archtest 提供结构门禁测试：把模块边界与依赖方向固化成可执行的断言。
//
// 本包只有测试文件：执行 `go test ./internal/archtest` 即可校验，
// 随 `go test ./...` 与 CI 自动运行。门禁规则见 docs/重构/模块化改造方案.md 第 5 节：
//   - R1 依赖边冻结白名单：新增跨包依赖必须显式登记；
//   - R2 分层禁止：L1 基础设施不得依赖 L2 领域编排，任何包不得依赖组合根 app；
//   - R3 包级注入点只减不增：导出函数 Set* / Configure / Bind* 必须在白名单内；
//   - 白名单里残留已删除的项同样报红，强制在收敛后清账。
package archtest

import (
	"bufio"
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

const modulePath = "example.com/ninevoxel/launcher"

// layer 表示模块分层；层内允许互依，只禁止向内层以外的方向依赖。
type layer int

const (
	layerInfra  layer = iota + 1 // L1 基础设施
	layerDomain                  // L2 领域编排
	layerRoot                    // L3 组合根 internal/app
	layerMain                    // 主包：只做 Wails 绑定壳
)

// layerOf 返回包所属层；未知包按基础设施处理并会在依赖边白名单里被拦住。
func layerOf(pkg string) layer {
	switch {
	case pkg == "main", strings.HasPrefix(pkg, "cmd/"):
		return layerMain // 可执行工具与 Wails 绑定壳同属最外层
	case pkg == "internal/app":
		return layerRoot
	}
	switch pkg {
	case "internal/settings", "internal/account", "internal/content", "internal/launch",
		"internal/instance", "internal/version", "internal/loader", "internal/runtime",
		"internal/download":
		return layerDomain
	}
	return layerInfra
}

// allowedEdges 是改造起点的依赖边快照（R1）。
//
// key 为包名（相对模块路径，主包记为 main），value 为允许 import 的内部包。
// 新增一条边必须在这里登记并说明原因；任何一条边都应能回答「为什么依赖它」。
// 收敛完成后应同步缩小此表。
var allowedEdges = map[string][]string{
	"main":                    {"internal/app", "internal/artifact", "internal/buildinfo", "internal/content", "internal/database", "internal/events", "internal/launch", "internal/logging", "internal/platform", "internal/settings"},
	"cmd/loader-capabilities": {"internal/loader", "internal/loadercap"},
	"internal/app":            {"internal/account", "internal/artifact", "internal/content", "internal/core", "internal/download", "internal/instance", "internal/launch", "internal/loader", "internal/logging", "internal/platform", "internal/runtime", "internal/settings", "internal/source", "internal/version"},
	"internal/account":        {"internal/artifact", "internal/buildinfo", "internal/database", "internal/events", "internal/logging", "internal/skin"},
	"internal/artifact":       {"internal/platform"},
	"internal/buildinfo":      {},
	"internal/content":        {"internal/artifact", "internal/buildinfo", "internal/events", "internal/fsutil", "internal/httpclient", "internal/logging", "internal/platform"},
	"internal/core":           {"internal/artifact", "internal/fsutil", "internal/platform"},
	"internal/database":       {"internal/artifact"},
	"internal/download":       {"internal/artifact", "internal/buildinfo", "internal/database", "internal/events", "internal/fsutil", "internal/httpclient", "internal/logging", "internal/platform", "internal/source"},
	"internal/events":         {},
	"internal/fsutil":         {},
	"internal/gamejava":       {},
	"internal/httpclient":     {},
	"internal/instance":       {"internal/artifact", "internal/core", "internal/database", "internal/download", "internal/events", "internal/fsutil", "internal/launch", "internal/loader", "internal/logging", "internal/platform", "internal/settings", "internal/version"},
	"internal/javaversion":    {},
	"internal/launch":         {"internal/artifact", "internal/buildinfo", "internal/core", "internal/database", "internal/events", "internal/gamejava", "internal/httpclient", "internal/javaversion", "internal/libresolve", "internal/logging", "internal/lwjgl2arm64", "internal/mcmeta", "internal/platform", "internal/settings", "internal/skin", "internal/textsafe"},
	"internal/libresolve":     {},
	"internal/loader":         {"internal/artifact", "internal/download", "internal/fsutil", "internal/httpclient", "internal/javaversion", "internal/loadercap", "internal/logging", "internal/platform", "internal/source", "internal/version"},
	"internal/loadercap":      {},
	"internal/logging":        {"internal/platform"},
	"internal/lwjgl2arm64":    {},
	"internal/mcmeta":         {"internal/libresolve"},
	"internal/platform":       {},
	"internal/runtime":        {"internal/artifact", "internal/database", "internal/download", "internal/events", "internal/httpclient", "internal/javaversion", "internal/logging", "internal/platform", "internal/textsafe", "internal/version"},
	"internal/settings":       {"internal/artifact", "internal/database", "internal/events", "internal/platform", "internal/source"},
	"internal/skin":           {},
	"internal/source":         {},
	"internal/textsafe":       {},
	"internal/version":        {"internal/artifact", "internal/download", "internal/fsutil", "internal/gamejava", "internal/httpclient", "internal/launch", "internal/libresolve", "internal/loadercap", "internal/logging", "internal/mcmeta", "internal/platform", "internal/source"},
}

// nonInjectionSets 是不属于依赖注入、但名字命中了 Set* 规则的例外（需逐条说明理由）。
var nonInjectionSets = map[string]string{
	// 测试辅助：临时注入宿主平台标识，不在生产装配中使用。
	"internal/lwjgl2arm64.SetHostGOOSForTest": "测试辅助函数，返回恢复原值的闭包",
}

// injectionPoints 是改造起点的包级注入点白名单（R3），只减不增。
//
// key 形如 `internal/<包>.<函数名>`。每收敛一个包就从中删掉对应条目，
// 门禁会阻止再把包级注入写回来。条目含义见 docs/重构/模块化改造方案.md W2/W3。
var injectionPoints = map[string]string{
	"internal/content.SetInstanceActivity":          "W2-1 content：改为构造注入",
	"internal/download.SetPlanSource":               "W2-2 download：改为构造注入",
	"internal/version.SetDataRootProvider":          "W2-3 version：改为构造注入",
	"internal/runtime.SetPreferredJavaPathProvider": "W2-4 runtime：改为构造注入",
	"internal/runtime.SetLocalJavaPathProvider":     "W2-4 runtime：改为构造注入",
	"internal/runtime.SetLegacyJavaPathMigration":   "W2-4 runtime：改为构造注入",
	"internal/source.SetDefaultSelector":            "W2-5 source：改为构造注入",
	"internal/source.SetDefaultModeProvider":        "W2-5 source：改为构造注入",
	"internal/instance.SetInstallJavaResolver":      "W2-6 instance：改为构造注入",
	"internal/launch.Configure":                     "W2-7 launch：改为构造注入",
	"internal/launch.SetAccountIdentityResolver":    "W2-7 launch：改为构造注入",
	"internal/launch.SetInstanceLaunchResolver":     "W2-7 launch：改为构造注入",
	"internal/launch.SetInstanceJavaResolver":       "W2-7 launch：改为构造注入",
	"internal/launch.SetJavaRuntimeResolvers":       "W2-7 launch：改为构造注入",
	"internal/launch.SetJavaMajorResolver":          "W2-7 launch：改为构造注入",
	"internal/launch.SetPlaySessionRecorder":        "W2-7 launch：改为构造注入",
	"internal/launch.SetPostLaunchHook":             "W2-7 launch：改为构造注入",
	"internal/launch.SetLaunchOutcomeHook":          "W2-7 launch：改为构造注入",
	"internal/launch.BindSupervisorEmitter":         "W3 组合根收口：绑定动作上移 internal/app",
	"internal/launch.BindAppToLaunchService":        "W3 组合根收口：绑定动作上移 internal/app",
	"internal/instance.BindCoreRebuildEmitterToApp": "W3 组合根收口：绑定动作上移 internal/app",
	"internal/settings.BindEmitterToApp":            "W3 组合根收口：绑定动作上移 internal/app",
}

// repoRoot 从当前目录向上查找 go.mod，返回仓库根与模块路径。
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("无法获取当前目录: %v", err)
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("未找到 go.mod，当前目录 %s 不在仓库内", dir)
		}
		dir = parent
	}
}

// pkgKey 把 go list 的 import path 归一化成白名单里的包名。
func pkgKey(importPath string) string {
	if importPath == modulePath {
		return "main"
	}
	return strings.TrimPrefix(importPath, modulePath+"/")
}

// go list 较慢（数秒），多个测试共用一次结果。
var (
	listOnce sync.Once
	listPkgs map[string][]string
	listErr  error
)

// listPackages 用 go list 取仓库内全部包及其内部 import。
func listPackages(t *testing.T, root string) map[string][]string {
	t.Helper()
	listOnce.Do(func() {
		listPkgs, listErr = runGoList(root)
	})
	if listErr != nil {
		t.Fatalf("%v", listErr)
	}
	return listPkgs
}

// runGoList 执行 go list 并解析「包|内部依赖」输出。
func runGoList(root string) (map[string][]string, error) {
	cmd := exec.Command("go", "list", "-f", "{{.ImportPath}}|{{join .Imports \" \"}}", "./...")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, &listError{err: err, output: string(out)}
	}
	packages := make(map[string][]string)
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "|", 2)
		key := pkgKey(parts[0])
		var deps []string
		if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
			for _, imp := range strings.Fields(parts[1]) {
				if imp == modulePath || strings.HasPrefix(imp, modulePath+"/") {
					deps = append(deps, pkgKey(imp))
				}
			}
		}
		sort.Strings(deps)
		packages[key] = deps
	}
	if scanErr := scanner.Err(); scanErr != nil {
		return nil, scanErr
	}
	if len(packages) == 0 {
		return nil, &listError{err: os.ErrNotExist, output: "go list 没有返回任何包"}
	}
	return packages, nil
}

// listError 把 go list 的退出码与输出合并成一条可读错误。
type listError struct {
	err    error
	output string
}

func (e *listError) Error() string { return "go list 失败: " + e.err.Error() + "\n" + e.output }

// TestDependencyEdges 执行 R1 依赖边冻结与 R2 分层规则。
func TestDependencyEdges(t *testing.T) {
	root := repoRoot(t)
	packages := listPackages(t, root)

	var problems []string

	// R1 + R2：逐包检查真实依赖边。
	for pkg, deps := range packages {
		allowed := allowedEdges[pkg]
		allowedSet := make(map[string]bool, len(allowed))
		for _, d := range allowed {
			allowedSet[d] = true
		}
		for _, dep := range deps {
			if !allowedSet[dep] {
				problems = append(problems, "R1 未登记依赖边："+pkg+" -> "+dep+
					"（在 internal/archtest 的 allowedEdges 中登记并写明理由）")
				continue
			}
			// R2：分层方向必须向内。
			if reason := checkLayer(pkg, dep); reason != "" {
				problems = append(problems, "R2 分层违规："+reason)
			}
		}
	}

	// R1 反向：白名单里登记了仓库中不存在的包名（改名/删除后必须清账）。
	for pkg, deps := range allowedEdges {
		if _, exists := packages[pkg]; !exists {
			problems = append(problems, "R1 白名单包含已不存在的包："+pkg)
			continue
		}
		actual := make(map[string]bool)
		for _, d := range packages[pkg] {
			actual[d] = true
		}
		for _, d := range deps {
			if !actual[d] {
				problems = append(problems, "R1 白名单包含已不存在的依赖边："+pkg+" -> "+d+"（已收敛则从 allowedEdges 删除）")
			}
		}
	}

	for _, p := range problems {
		t.Error(p)
	}
}

// checkLayer 判断 from -> to 是否违反分层方向；返回空串表示合法。
func checkLayer(from, to string) string {
	if to == "internal/app" && from != "main" {
		return from + " -> internal/app（组合根不得被任何 internal 包依赖）"
	}
	if from == "main" || from == "internal/app" {
		return "" // 主包与组合根可以依赖任意内层
	}
	if layerOf(from) == layerInfra && layerOf(to) != layerInfra {
		return from + "（L1） -> " + to + "（L2/L3，基础设施不得依赖领域）"
	}
	return ""
}

// hasInjectedGlobalState 判断包级导出函数是否是依赖注入/全局接线入口。
//
// 规则：包级函数（无接收者）且名字满足 Set* / Configure / Bind*。
// 是否真的写包级状态由白名单人工确认——命中规则就要求登记，避免新的隐式装配。
func injectionFuncName(name string) bool {
	if name == "Configure" {
		return true
	}
	for _, prefix := range []string{"Set", "Bind"} {
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix) {
			next := rune(name[len(prefix)])
			if next >= 'A' && next <= 'Z' {
				return true
			}
		}
	}
	return false
}

// scanInjectionPoints 用 go/ast 扫描 internal 下所有非测试 Go 文件的包级注入函数。
func scanInjectionPoints(t *testing.T, root string) map[string]bool {
	t.Helper()
	found := make(map[string]bool)
	fset := token.NewFileSet()
	internalDir := filepath.Join(root, "internal")
	entries, err := os.ReadDir(internalDir)
	if err != nil {
		t.Fatalf("读取 internal 目录失败: %v", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pkgName := "internal/" + entry.Name()
		dir := filepath.Join(internalDir, entry.Name())
		files, readErr := os.ReadDir(dir)
		if readErr != nil {
			t.Fatalf("读取 %s 失败: %v", dir, readErr)
		}
		for _, file := range files {
			name := file.Name()
			if file.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			parsed, parseErr := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
			if parseErr != nil {
				t.Fatalf("解析 %s 失败: %v", name, parseErr)
			}
			for _, decl := range parsed.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Name == nil || !ast.IsExported(fn.Name.Name) {
					continue
				}
				if !injectionFuncName(fn.Name.Name) {
					continue
				}
				key := pkgName + "." + fn.Name.Name
				if _, exempt := nonInjectionSets[key]; exempt {
					continue
				}
				found[key] = true
			}
		}
	}
	return found
}

// TestInjectionPointWhitelist 执行 R3：包级注入点只减不增。
func TestInjectionPointWhitelist(t *testing.T) {
	root := repoRoot(t)
	found := scanInjectionPoints(t, root)

	for key := range found {
		if _, allowed := injectionPoints[key]; !allowed {
			t.Errorf("R3 新增包级注入点 %s：请改为构造注入（Deps + New），不要新增 Set*/Configure/Bind* 形式的全局接线", key)
		}
	}
	for key, note := range injectionPoints {
		if !found[key] {
			t.Errorf("R3 白名单条目 %s 已不存在于代码中（%s）：请从 injectionPoints 删除，完成清账", key, note)
		}
	}
}

// TestMainOnlyWailsShell 执行 R4：主包只允许做 Wails 绑定壳，不直接依赖领域实现细节。
//
// 与 R1 的差别：R1 管"能不能依赖"，本测试额外要求主包不得新增对 internal 包的依赖，
// 新增绑定必须通过 internal/app 组合根暴露。
func TestMainOnlyWailsShell(t *testing.T) {
	root := repoRoot(t)
	packages := listPackages(t, root)
	allowed := map[string]bool{}
	for _, d := range allowedEdges["main"] {
		allowed[d] = true
	}
	for _, dep := range packages["main"] {
		if !allowed[dep] {
			t.Errorf("R4 主包新增依赖 %s：请改为在 internal/app 中装配，主包只保留 Wails 绑定壳", dep)
		}
	}
}
