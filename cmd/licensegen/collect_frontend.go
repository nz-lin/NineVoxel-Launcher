package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// npmPackageJSON 只解析生产依赖闭包遍历所需的字段。
type npmPackageJSON struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	Dependencies map[string]string `json:"dependencies"`
}

// npmPackage 是遍历过程中解析出的一个前端包。
type npmPackage struct {
	Name    string
	Version string
	RealDir string
	Deps    map[string]string
}

// frontendRootPackage 对应 frontend/package.json，只读取 dependencies。
type frontendRootPackage struct {
	Dependencies map[string]string `json:"dependencies"`
}

// collectFrontendComponents 从 frontend/package.json 的 dependencies 出发，
// 按 Node 解析规则遍历生产依赖闭包并复制各包根部许可文件。
//
// wailsRuntimeLicense 是 @wailsio/runtime 缺少 LICENSE 时回退使用的
// Wails v3 Go 模块根 LICENSE 字节。
func collectFrontendComponents(root string, wailsRuntimeLicense []byte) ([]*Component, error) {
	frontendDir := filepath.Join(root, "frontend")
	rootPackagePath := filepath.Join(frontendDir, "package.json")
	rootData, err := os.ReadFile(rootPackagePath)
	if err != nil {
		return nil, fmt.Errorf("读取 frontend/package.json 失败：%w", err)
	}
	var rootPackage frontendRootPackage
	if err := json.Unmarshal(rootData, &rootPackage); err != nil {
		return nil, fmt.Errorf("解析 frontend/package.json 失败：%w", err)
	}

	packages, err := resolveProductionClosure(frontendDir, rootPackage.Dependencies)
	if err != nil {
		return nil, err
	}

	components := make([]*Component, 0, len(packages))
	for _, pkg := range packages {
		component, err := buildFrontendComponent(pkg, wailsRuntimeLicense)
		if err != nil {
			return nil, err
		}
		components = append(components, component)
	}
	return components, nil
}

// resolveProductionClosure 以 BFS 遍历生产依赖闭包。
//
// 解析规则与 Node 一致：从包真实路径（EvalSymlinks 后，兼容 pnpm 的 .pnpm
// 虚拟存储与 junction）开始逐级向上查找 node_modules/<dep>/package.json。
// 同一包名只保留一个组件；同名不同版本直接报错，因为 manifest 的组件 id
// 不包含版本，无法表达多版本共存。
func resolveProductionClosure(frontendDir string, rootDependencies map[string]string) ([]*npmPackage, error) {
	byName := make(map[string]*npmPackage)
	realDirToName := make(map[string]string)

	type queueItem struct {
		name    string
		fromDir string
	}
	queue := make([]queueItem, 0, len(rootDependencies))
	for name := range rootDependencies {
		queue = append(queue, queueItem{name: name, fromDir: frontendDir})
	}
	sort.Slice(queue, func(i, j int) bool { return queue[i].name < queue[j].name })

	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		if _, exists := byName[item.name]; exists {
			continue
		}

		realDir, err := resolveNodePackageDir(item.name, item.fromDir)
		if err != nil {
			return nil, err
		}
		if _, ok := realDirToName[realDir]; ok {
			// pnpm 虚拟存储中同一真实包可能通过多个 junction 被引用，按真实路径去重。
			continue
		}

		pkg, err := readNpmPackage(realDir)
		if err != nil {
			return nil, err
		}
		if pkg.Name == "" {
			pkg.Name = item.name
		}
		if existing, ok := byName[pkg.Name]; ok {
			if existing.Version != pkg.Version {
				return nil, fmt.Errorf("前端生产依赖 %s 存在多个版本：%s 与 %s，manifest 无法在同一 id 下表达",
					pkg.Name, existing.Version, pkg.Version)
			}
			continue
		}

		byName[pkg.Name] = pkg
		realDirToName[realDir] = pkg.Name

		depNames := make([]string, 0, len(pkg.Deps))
		for depName := range pkg.Deps {
			depNames = append(depNames, depName)
		}
		sort.Strings(depNames)
		for _, depName := range depNames {
			queue = append(queue, queueItem{name: depName, fromDir: realDir})
		}
	}

	packages := make([]*npmPackage, 0, len(byName))
	for _, pkg := range byName {
		packages = append(packages, pkg)
	}
	sort.Slice(packages, func(i, j int) bool { return packages[i].Name < packages[j].Name })
	return packages, nil
}

// resolveNodePackageDir 按 Node 解析规则从 fromDir 逐级向上查找
// node_modules/<name>，返回 EvalSymlinks 后的真实目录。
func resolveNodePackageDir(name, fromDir string) (string, error) {
	dir := fromDir
	for {
		candidate := filepath.Join(dir, "node_modules", filepath.FromSlash(name))
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			realDir, err := evalRealPath(candidate)
			if err != nil {
				// 真实路径解析失败时退化为原始路径，仍可读取 package.json。
				return candidate, nil
			}
			return realDir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("在 node_modules 中找不到前端包 %s（自 %s 向上查找）", name, fromDir)
		}
		dir = parent
	}
}

// readNpmPackage 读取包目录下的 package.json。
func readNpmPackage(dir string) (*npmPackage, error) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, fmt.Errorf("读取 %s/package.json 失败：%w", dir, err)
	}
	var pkg npmPackageJSON
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil, fmt.Errorf("解析 %s/package.json 失败：%w", dir, err)
	}
	return &npmPackage{
		Name:    pkg.Name,
		Version: pkg.Version,
		RealDir: dir,
		Deps:    pkg.Dependencies,
	}, nil
}

// buildFrontendComponent 复制单个前端包根部许可文件并识别许可。
func buildFrontendComponent(pkg *npmPackage, wailsRuntimeLicense []byte) (*Component, error) {
	component := &Component{
		ID:      "frontend/" + pkg.Name,
		Group:   "frontend",
		Name:    pkg.Name,
		Version: pkg.Version,
		files:   make(map[string][]byte),
	}

	entries, err := os.ReadDir(pkg.RealDir)
	if err != nil {
		return nil, fmt.Errorf("读取前端包目录 %s 失败：%w", pkg.Name, err)
	}
	rootFiles := make(map[string][]byte)
	for _, entry := range entries {
		if entry.IsDir() || !isLicenseFileName(entry.Name(), frontendLicensePrefixes) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(pkg.RealDir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("读取前端许可文件 %s 失败：%w", entry.Name(), err)
		}
		relPath := "licenses/frontend/" + pkg.Name + "/" + entry.Name()
		component.files[relPath] = data
		rootFiles[entry.Name()] = data
	}

	// @wailsio/runtime 发布包未携带 LICENSE，回退复制同源 Wails v3 Go 模块的 MIT 文本。
	if len(rootFiles) == 0 {
		if pkg.Name != "@wailsio/runtime" {
			return nil, fmt.Errorf("前端包 %s@%s 根部未找到任何许可文件", pkg.Name, pkg.Version)
		}
		if len(wailsRuntimeLicense) == 0 {
			return nil, fmt.Errorf("@wailsio/runtime 缺少 LICENSE 回退文本（Wails v3 Go 模块 LICENSE 为空）")
		}
		relPath := "licenses/frontend/@wailsio/runtime/LICENSE"
		component.files[relPath] = wailsRuntimeLicense
		rootFiles["LICENSE"] = wailsRuntimeLicense
		component.Note = "该 npm 包未随附 LICENSE 文件；许可文本回退复制自同源 Wails v3 仓库的 Go 模块 " +
			"github.com/wailsapp/wails/v3 v3.0.0 根目录 LICENSE，Wails v3 以 MIT 许可发布。"
	}

	licenseIDs, err := primaryLicenseIDs(rootFiles)
	if err != nil {
		return nil, fmt.Errorf("前端包 %s@%s：%w", pkg.Name, pkg.Version, err)
	}
	component.License = joinLicenseIDs(licenseIDs)
	component.LicenseFiles = sortedKeys(component.files)
	return component, nil
}
