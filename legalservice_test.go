package main

import (
	"strings"
	"testing"
)

// TestLegalServiceSnapshotIncludesBundledNotices 校验应用内许可查看所依赖的嵌入内容完整。
//
// 这些断言同时防止后续依赖升级时只更新 go.mod / package.json 却忘记运行
// `go run ./cmd/licensegen`：清单、许可文件与第三方声明必须始终一致。
func TestLegalServiceSnapshotIncludesBundledNotices(t *testing.T) {
	overview, err := (&LegalService{}).Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() 返回错误：%v", err)
	}

	documents := make(map[string]LegalDocument, len(overview.Documents))
	for _, doc := range overview.Documents {
		if strings.TrimSpace(doc.Content) == "" {
			t.Errorf("许可文档 %q 内容为空", doc.Path)
		}
		documents[doc.Path] = doc
	}

	licenseDoc, ok := documents["LICENSE"]
	if !ok {
		t.Fatal("缺少项目 LICENSE 文档")
	}
	if licenseDoc.Group != "project" || !strings.Contains(licenseDoc.Content, "MIT License") {
		t.Errorf("项目 LICENSE 文档内容或分组异常：group=%q", licenseDoc.Group)
	}

	noticesDoc, ok := documents["THIRD_PARTY_NOTICES.md"]
	if !ok {
		t.Fatal("缺少 THIRD_PARTY_NOTICES.md 文档")
	}
	for _, want := range []string{
		"Microsoft Edge WebView2",
		"https://learn.microsoft.com/microsoft-edge/webview2/concepts/distribution",
		"ASM",
		"lucide-react",
		"@fontsource/jetbrains-mono",
	} {
		if !strings.Contains(noticesDoc.Content, want) {
			t.Errorf("THIRD_PARTY_NOTICES.md 缺少关键说明 %q", want)
		}
	}

	groupCounts := map[string]int{}
	componentByID := make(map[string]LegalComponent, len(overview.Components))
	for _, component := range overview.Components {
		groupCounts[component.Group]++
		componentByID[component.ID] = component
		if component.Name == "" || component.License == "" {
			t.Errorf("组件 %q 缺少名称或许可标识", component.ID)
		}
		if len(component.LicenseFiles) == 0 {
			t.Errorf("组件 %q 没有随附许可文件", component.ID)
		}
		for _, filePath := range component.LicenseFiles {
			doc, exists := documents[filePath]
			if !exists {
				t.Errorf("组件 %q 声明的许可文件 %q 不在文档列表中", component.ID, filePath)
				continue
			}
			if doc.Group != component.Group {
				t.Errorf("许可文件 %q 分组为 %q，期望 %q", filePath, doc.Group, component.Group)
			}
			if strings.TrimSpace(doc.Title) == "" {
				t.Errorf("许可文件 %q 标题为空", filePath)
			}
		}
	}

	if groupCounts["go"] < 16 {
		t.Errorf("Go 模块组件数量为 %d，期望不少于 16", groupCounts["go"])
	}
	if groupCounts["frontend"] < 7 {
		t.Errorf("前端运行时组件数量为 %d，期望不少于 7", groupCounts["frontend"])
	}
	if groupCounts["java"] < 1 {
		t.Errorf("Java 组件数量为 %d，期望不少于 1", groupCounts["java"])
	}

	if component, ok := componentByID["java/asm"]; !ok {
		t.Error("缺少 java/asm 组件")
	} else if component.License != "BSD-3-Clause" {
		t.Errorf("java/asm 许可为 %q，期望 BSD-3-Clause", component.License)
	} else if doc, ok := documents["licenses/java/asm/LICENSE-ASM.txt"]; !ok {
		t.Error("缺少 ASM 许可文档")
	} else if doc.Title != "ASM 9.9.1 — LICENSE-ASM.txt" {
		t.Errorf("ASM 文档标题为 %q，期望按组件目录裁剪后的相对路径", doc.Title)
	}
	if component, ok := componentByID["frontend/lucide-react"]; !ok {
		t.Error("缺少 frontend/lucide-react 组件")
	} else if component.License != "ISC AND MIT" {
		t.Errorf("frontend/lucide-react 许可为 %q，期望 ISC AND MIT", component.License)
	}
	for _, id := range []string{
		"frontend/@fontsource/jetbrains-mono",
		"frontend/@fontsource/plus-jakarta-sans",
	} {
		if component, ok := componentByID[id]; !ok {
			t.Errorf("缺少 %s 组件", id)
		} else if component.License != "OFL-1.1" {
			t.Errorf("%s 许可为 %q，期望 OFL-1.1", id, component.License)
		}
	}
	if component, ok := componentByID["frontend/@wailsio/runtime"]; !ok {
		t.Error("缺少 frontend/@wailsio/runtime 组件")
	} else if component.License != "MIT" || len(component.LicenseFiles) == 0 {
		t.Errorf("@wailsio/runtime 许可信息异常：%+v", component)
	}

	for _, filePath := range []string{
		"licenses/go/github.com/wailsapp/wails/v3/internal/webview2/webviewloader/LICENSE",
		"licenses/go/github.com/wailsapp/wails/v3/internal/go-common-file-dialog/LICENSE",
		"licenses/go/modernc.org/sqlite/LICENSE-3RD-PARTY.md",
		"licenses/go/golang.org/x/sys/PATENTS",
	} {
		if _, ok := documents[filePath]; !ok {
			t.Errorf("缺少随包组件的许可文件 %q", filePath)
		}
	}

	if overview.Documents[0].Path != "LICENSE" || overview.Documents[1].Path != "THIRD_PARTY_NOTICES.md" {
		t.Errorf("文档应以 LICENSE、THIRD_PARTY_NOTICES.md 开头，实际为 %q、%q", overview.Documents[0].Path, overview.Documents[1].Path)
	}
}

// TestLegalServiceName 确认 Wails 服务名稳定，避免生成绑定后的调用标识漂移。
func TestLegalServiceName(t *testing.T) {
	if got := (&LegalService{}).ServiceName(); got != "LegalService" {
		t.Fatalf("ServiceName() = %q，期望 LegalService", got)
	}
}

// TestFormatLegalTitle 覆盖顶层文件、多文件与模块内嵌路径的标题生成。
func TestFormatLegalTitle(t *testing.T) {
	cases := []struct {
		name    string
		version string
		relPath string
		want    string
	}{
		{name: "react", version: "19.3.1", relPath: "LICENSE", want: "react 19.3.1 — LICENSE"},
		{name: "modernc.org/sqlite", version: "v1.61.0", relPath: "LICENSE-3RD-PARTY.md", want: "modernc.org/sqlite v1.61.0 — LICENSE-3RD-PARTY.md"},
		{name: "ASM", version: "9.9.1", relPath: "LICENSE-ASM.txt", want: "ASM 9.9.1 — LICENSE-ASM.txt"},
		{name: "github.com/wailsapp/wails/v3", version: "v3.0.0", relPath: "internal/webview2/webviewloader/LICENSE", want: "github.com/wailsapp/wails/v3 v3.0.0 — internal/webview2/webviewloader/LICENSE"},
	}
	for _, tc := range cases {
		if got := formatLegalTitle(tc.name, tc.version, tc.relPath); got != tc.want {
			t.Errorf("formatLegalTitle(%q, %q, %q) = %q，期望 %q", tc.name, tc.version, tc.relPath, got, tc.want)
		}
	}
}
