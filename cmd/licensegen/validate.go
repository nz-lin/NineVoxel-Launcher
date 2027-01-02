package main

import (
	"fmt"
	"sort"
)

// expectedGoModules 是 F-01 核查确认的 go.mod Require 模块集合（16 个）。
// 生成器按 go.mod 实际内容收集，此白名单用于在依赖增删时显式提醒更新合规清单，
// 避免解析逻辑漏包却静默产出不完整的 manifest。
var expectedGoModules = map[string]bool{
	"github.com/wailsapp/wails/v3":     true,
	"modernc.org/sqlite":               true,
	"github.com/adrg/xdg":              true,
	"github.com/coder/websocket":       true,
	"github.com/dustin/go-humanize":    true,
	"github.com/go-ole/go-ole":         true,
	"github.com/godbus/dbus/v5":        true,
	"github.com/google/uuid":           true,
	"github.com/mattn/go-colorable":    true,
	"github.com/mattn/go-isatty":       true,
	"github.com/ncruces/go-strftime":   true,
	"github.com/remyoudompheng/bigfft": true,
	"golang.org/x/sys":                 true,
	"modernc.org/libc":                 true,
	"modernc.org/mathutil":             true,
	"modernc.org/memory":               true,
}

// expectedFrontendPackages 是生产依赖闭包应得到的 7 个包。
var expectedFrontendPackages = map[string]bool{
	"react":                         true,
	"react-dom":                     true,
	"scheduler":                     true,
	"lucide-react":                  true,
	"@wailsio/runtime":              true,
	"@fontsource/jetbrains-mono":    true,
	"@fontsource/plus-jakarta-sans": true,
}

// expectedJavaComponents 是覆盖层 Agent Jar 内提取的组件 ID 与展示名。
var expectedJavaComponents = map[string]string{
	"java/asm":          "ASM",
	"java/noto-sans-sc": "Noto Sans SC",
}

// validateComponents 校验收集结果与 F-01/F-03 核查的组件集合一致，
// 并确保每个组件都有许可标识与至少一个许可文件。
func validateComponents(components []*Component) error {
	goNames := make(map[string]bool)
	frontendNames := make(map[string]bool)
	javaIDs := make(map[string]bool)

	for _, component := range components {
		if component.License == "" {
			return fmt.Errorf("组件 %s 缺少许可标识", component.ID)
		}
		if len(component.LicenseFiles) == 0 {
			return fmt.Errorf("组件 %s 缺少许可文件", component.ID)
		}
		switch component.Group {
		case "go":
			goNames[component.Name] = true
		case "frontend":
			frontendNames[component.Name] = true
		case "java":
			expectedName, ok := expectedJavaComponents[component.ID]
			if !ok || component.Name != expectedName {
				return fmt.Errorf("Java 组件元数据异常：%s (%s)", component.ID, component.Name)
			}
			javaIDs[component.ID] = true
		default:
			return fmt.Errorf("未知组件分组：%s", component.Group)
		}
	}

	if err := expectSameSet("Go 模块", goNames, expectedGoModules); err != nil {
		return err
	}
	if err := expectSameSet("前端运行时包", frontendNames, expectedFrontendPackages); err != nil {
		return err
	}
	expectedJavaIDs := make(map[string]bool, len(expectedJavaComponents))
	for id := range expectedJavaComponents {
		expectedJavaIDs[id] = true
	}
	if err := expectSameSet("Java 组件", javaIDs, expectedJavaIDs); err != nil {
		return err
	}
	return nil
}

// expectSameSet 比较实际集合与期望白名单，返回包含缺失/多余项的错误。
func expectSameSet(label string, actual, expected map[string]bool) error {
	missing := make([]string, 0)
	extra := make([]string, 0)
	for name := range expected {
		if !actual[name] {
			missing = append(missing, name)
		}
	}
	for name := range actual {
		if !expected[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) == 0 && len(extra) == 0 {
		return nil
	}
	return fmt.Errorf("%s集合与预期不一致；缺失 %v，多余 %v。若依赖已合法变更，请同步更新 cmd/licensegen/validate.go 与合规核查结论",
		label, missing, extra)
}
