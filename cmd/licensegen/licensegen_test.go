package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDetectLicenseIDs 覆盖 F-01 要求的全部许可识别结果与多许可组合。
func TestDetectLicenseIDs(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{
			name: "MIT 标准文本",
			content: `MIT License

Copyright (c) 2026 Example

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.`,
			want: []string{"MIT"},
		},
		{
			name: "BSD-3-Clause 含背书禁止条款",
			content: `Copyright (c) 2017 The Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
this list of conditions and the following disclaimer in the documentation
and/or other materials provided with the distribution.

3. Neither the name of the copyright holder nor the names of its contributors
may be used to endorse or promote products derived from this software without
specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES ARE DISCLAIMED.`,
			want: []string{"BSD-3-Clause"},
		},
		{
			name: "BSD-3-Clause 复数 names 措辞（modernc.org/memory）",
			content: `Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

   * Redistributions of source code must retain the above copyright notice.
   * Redistributions in binary form must reproduce the above copyright notice.
   * Neither the names of the authors nor the names of the contributors may be
     used to endorse or promote products derived from this software without
     specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS".`,
			want: []string{"BSD-3-Clause"},
		},
		{
			name: "BSD-2-Clause 无背书条款（godbus/dbus）",
			content: `Copyright (c) 2013 Georg Reinke. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice,
this list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
this list of conditions and the following disclaimer in the documentation
and/or other materials provided with the distribution.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES ARE DISCLAIMED.`,
			want: []string{"BSD-2-Clause"},
		},
		{
			name: "ISC 标准文本（coder/websocket）",
			content: `Copyright (c) 2025 Coder

Permission to use, copy, modify, and distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS.`,
			want: []string{"ISC"},
		},
		{
			name: "ISC 含 and/or distribute 措辞（webviewloader）",
			content: `ISC License (ISC)

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES.`,
			want: []string{"ISC"},
		},
		{
			name: "OFL-1.1 字体许可",
			content: `Copyright 2020 The Font Authors

This Font Software is licensed under the SIL Open Font License, Version 1.1.
This license is copied below.

SIL OPEN FONT LICENSE Version 1.1 - 26 February 2007
PREAMBLE`,
			want: []string{"OFL-1.1"},
		},
		{
			name: "lucide-react 单文件同时含 ISC 与 Feather MIT",
			content: `ISC License

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES.

---

The MIT License (MIT) (for portions derived from Feather)

Copyright (c) 2013-2023 Cole Bemis

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.`,
			want: []string{"ISC", "MIT"},
		},
		{
			name:    "PATENTS 专利授权附加文本不识别为许可",
			content: "Additional IP Rights Grant (Patents)\n\nGoogle hereby grants to You a perpetual, worldwide, non-exclusive patent license.\n",
			want:    nil,
		},
		{
			name: "显式 SPDX 标识补充识别",
			content: `SPDX-License-Identifier: Apache-2.0
Some copyright text without standard grant clauses.`,
			want: []string{"Apache-2.0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectLicenseIDs(tt.content)
			if !equalStringSlices(got, tt.want) {
				t.Fatalf("detectLicenseIDs() = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestJoinLicenseIDs 验证多许可组合按字典序以 AND 连接。
func TestJoinLicenseIDs(t *testing.T) {
	if got := joinLicenseIDs([]string{"MIT", "ISC"}); got != "ISC AND MIT" {
		t.Fatalf("joinLicenseIDs() = %q, want %q", got, "ISC AND MIT")
	}
	if got := joinLicenseIDs([]string{"BSD-3-Clause"}); got != "BSD-3-Clause" {
		t.Fatalf("joinLicenseIDs(single) = %q", got)
	}
	if got := joinLicenseIDs(nil); got != "" {
		t.Fatalf("joinLicenseIDs(nil) = %q, want empty", got)
	}
}

// TestIsLicenseFileName 验证前缀匹配大小写不敏感且覆盖带后缀文件。
func TestIsLicenseFileName(t *testing.T) {
	cases := map[string]bool{
		"LICENSE":              true,
		"license":              true,
		"LICENSE.txt":          true,
		"LICENSE-3RD-PARTY.md": true,
		"LICENSE-SQLITE_VEC":   true,
		"LICENCE":              true,
		"COPYING":              true,
		"NOTICE":               true,
		"PATENTS":              true,
		"README.md":            false,
		"licensee.txt":         true, // 前缀匹配，LICENSE 开头即视为许可类文件
	}
	for name, want := range cases {
		if got := isLicenseFileName(name, goLicensePrefixes); got != want {
			t.Errorf("isLicenseFileName(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestMarkdownFence 验证围栏长度随正文最长反引号游程动态增长。
func TestMarkdownFence(t *testing.T) {
	if got := markdownFence("plain text"); got != "```" {
		t.Fatalf("普通文本围栏 = %q, want ```", got)
	}
	content := "a\n````\nb\n`````\n"
	fence := markdownFence(content)
	if len(fence) != 6 {
		t.Fatalf("含 5 个连续反引号时围栏长度 = %d, want 6", len(fence))
	}
	if strings.Contains(content, fence) {
		t.Fatal("围栏长度必须大于正文内最长反引号游程")
	}
}

// TestSortComponents 验证分组顺序（go → frontend → java）与组内字典序。
func TestSortComponents(t *testing.T) {
	components := []*Component{
		{Group: "java", Name: "ASM"},
		{Group: "frontend", Name: "react"},
		{Group: "go", Name: "golang.org/x/sys"},
		{Group: "go", Name: "github.com/adrg/xdg"},
		{Group: "frontend", Name: "@wailsio/runtime"},
	}
	sortComponents(components)
	got := make([]string, len(components))
	for i, c := range components {
		got[i] = c.Group + "/" + c.Name
	}
	want := []string{
		"go/github.com/adrg/xdg",
		"go/golang.org/x/sys",
		"frontend/@wailsio/runtime",
		"frontend/react",
		"java/ASM",
	}
	if !equalStringSlices(got, want) {
		t.Fatalf("排序结果 = %v, want %v", got, want)
	}
}

// TestPrimaryLicenseIDs 验证主许可文件优先精确 LICENSE，且附加文件不污染识别。
func TestPrimaryLicenseIDs(t *testing.T) {
	rootFiles := map[string][]byte{
		"LICENSE":            []byte("MIT License\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of the Software, to deal in the Software.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\"."),
		"LICENSE-SQLITE":     []byte("SQLite Is Public Domain\nAll code dedicated to public domain."),
		"LICENSE-SQLITE_VEC": []byte("MIT License\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of the Software, to deal in the Software.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\"."),
	}
	ids, err := primaryLicenseIDs(rootFiles)
	if err != nil {
		t.Fatalf("primaryLicenseIDs 返回错误：%v", err)
	}
	if got := joinLicenseIDs(ids); got != "MIT" {
		t.Fatalf("主许可识别 = %q, want MIT（不应并入附加文件）", got)
	}

	// 无精确 LICENSE 时按字典序回退到第一个可识别文件。
	fallback := map[string][]byte{
		"LICENSE.txt": []byte("Copyright\n\nPermission to use, copy, modify, and distribute this software for any purpose.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\" AND THE AUTHOR DISCLAIMS ALL WARRANTIES."),
	}
	ids, err = primaryLicenseIDs(fallback)
	if err != nil {
		t.Fatalf("回退识别返回错误：%v", err)
	}
	if got := joinLicenseIDs(ids); got != "ISC" {
		t.Fatalf("回退主许可识别 = %q, want ISC", got)
	}
}

// fixtureComponents 构造覆盖三个分组的测试组件与文件数据。
func fixtureComponents() ([]*Component, map[string][]byte) {
	goLicense := []byte("MIT License\n\nCopyright (c) 2026 Example\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of the Software, to deal in the Software without restriction.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\".\n")
	feLicense := []byte("ISC License\n\nPermission to use, copy, modify, and/or distribute this software.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\" AND THE AUTHOR DISCLAIMS ALL WARRANTIES.\n\n---\n\nThe MIT License (MIT) (for portions derived from Feather)\n\nPermission is hereby granted, free of charge, to any person obtaining a copy of the Software, to deal in the Software.\n\nTHE SOFTWARE IS PROVIDED \"AS IS\".\n")
	javaLicense := []byte("ASM: a very small and fast Java bytecode manipulation framework\n\nRedistribution and use in source and binary forms, with or without modification, are permitted provided that the following conditions are met:\n1. Redistributions of source code must retain the above copyright notice.\n2. Redistributions in binary form must reproduce the above copyright notice.\n3. Neither the name of the copyright holders nor the names of its contributors may be used to endorse or promote products derived from this software without specific prior written permission.\n\nTHIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS \"AS IS\".\n")
	fontLicense := []byte("Copyright 2014-2021 Adobe (http://www.adobe.com/), with Reserved Font Name 'Source'\n\nThis Font Software is licensed under the SIL Open Font License, Version 1.1.\n\nSIL OPEN FONT LICENSE Version 1.1 - 26 February 2007\n")

	goPath := "licenses/go/github.com/example/one/LICENSE"
	fePath := "licenses/frontend/lucide-react/LICENSE"
	javaPath := "licenses/java/asm/LICENSE-ASM.txt"
	fontPath := "licenses/java/noto-sans-sc/OFL.txt"

	components := []*Component{
		{
			ID: "java/asm", Group: "java", Name: "ASM", Version: "9.9.1",
			License: "BSD-3-Clause", LicenseFiles: []string{javaPath},
			files: map[string][]byte{javaPath: javaLicense},
		},
		{
			ID: "java/noto-sans-sc", Group: "java", Name: "Noto Sans SC", Version: "2.004",
			License: "OFL-1.1", LicenseFiles: []string{fontPath},
			files: map[string][]byte{fontPath: fontLicense},
		},
		{
			ID: "frontend/lucide-react", Group: "frontend", Name: "lucide-react", Version: "0.546.0",
			License: "ISC AND MIT", LicenseFiles: []string{fePath},
			files: map[string][]byte{fePath: feLicense},
		},
		{
			ID: "go/github.com/example/one", Group: "go", Name: "github.com/example/one", Version: "v1.0.0",
			License: "MIT", LicenseFiles: []string{goPath},
			files: map[string][]byte{goPath: goLicense},
		},
	}
	files := map[string][]byte{
		goPath:   goLicense,
		fePath:   feLicense,
		javaPath: javaLicense,
		fontPath: fontLicense,
	}
	return components, files
}

// TestRenderManifestStableAndOrdered 验证 manifest 字段顺序、缩进、末尾换行与排序。
func TestRenderManifestStableAndOrdered(t *testing.T) {
	components, _ := fixtureComponents()
	sortComponents(components)

	first, err := renderManifest(components)
	if err != nil {
		t.Fatalf("renderManifest 错误：%v", err)
	}
	second, err := renderManifest(components)
	if err != nil {
		t.Fatalf("第二次 renderManifest 错误：%v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("manifest 渲染不幂等")
	}
	if !bytes.HasSuffix(first, []byte("}\n")) {
		t.Fatal("manifest 必须以 } + LF 结尾")
	}
	if !strings.HasPrefix(string(first), "{\n  \"schemaVersion\": 1,\n  \"components\": [\n") {
		t.Fatalf("manifest 头部格式不符：\n%s", string(first))
	}
	if strings.Contains(string(first), "\r") {
		t.Fatal("manifest 必须使用 LF 行尾")
	}
	// components 数组元素对象位于 4 空格，其字段位于 6 空格缩进。
	if !strings.Contains(string(first), "\n      \"id\": \"go/github.com/example/one\",") {
		t.Fatal("manifest 组件字段缩进或顺序不符")
	}

	var decoded Manifest
	if err := json.Unmarshal(first, &decoded); err != nil {
		t.Fatalf("manifest 不是合法 JSON：%v", err)
	}
	if decoded.SchemaVersion != 1 || len(decoded.Components) != 4 {
		t.Fatalf("manifest 顶层字段异常：%+v", decoded)
	}
	gotIDs := []string{decoded.Components[0].ID, decoded.Components[1].ID, decoded.Components[2].ID, decoded.Components[3].ID}
	wantIDs := []string{"go/github.com/example/one", "frontend/lucide-react", "java/asm", "java/noto-sans-sc"}
	if !equalStringSlices(gotIDs, wantIDs) {
		t.Fatalf("manifest 组件顺序 = %v, want %v", gotIDs, wantIDs)
	}

	// 无 note 时不得输出空 note 字段。
	if strings.Contains(string(first), "\"note\"") {
		t.Fatal("omitempty 的 note 不应出现在无 note 组件中")
	}

	// 中文 note 与 HTML 字符不应被转义。
	components[0].Note = "同源仓库 <wails> 的 MIT 许可"
	noted, err := renderManifest(components)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(noted), "同源仓库 <wails> 的 MIT 许可") {
		t.Fatalf("note 应原样输出且不做 HTML 转义：\n%s", string(noted))
	}
}

// TestRenderNoticesRequiredContentAndIdempotent 验证声明文档覆盖全部必需要节且幂等。
func TestRenderNoticesRequiredContentAndIdempotent(t *testing.T) {
	components, files := fixtureComponents()
	sortComponents(components)

	first, err := renderNotices(components, files)
	if err != nil {
		t.Fatalf("renderNotices 错误：%v", err)
	}
	second, err := renderNotices(components, files)
	if err != nil {
		t.Fatalf("第二次 renderNotices 错误：%v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("THIRD_PARTY_NOTICES.md 渲染不幂等")
	}
	if bytes.Contains(first, []byte("\r")) {
		t.Fatal("声明文档必须使用 LF 行尾")
	}
	if !bytes.HasSuffix(first, []byte("\n")) {
		t.Fatal("声明文档必须以换行结尾")
	}

	content := string(first)
	required := []string{
		"go run ./cmd/licensegen",
		"请勿手工编辑",
		"以 MIT License 发布",
		"非官方声明与商标",
		"Mojang Synergies AB",
		"组件总览",
		"Microsoft Edge WebView2 Runtime 引导程序",
		"MicrosoftEdgeWebview2Setup.exe /silent /install",
		"wails3 generate webview2bootstrapper",
		"build/windows/nsis/MicrosoftEdgeWebview2Setup.exe",
		"https://learn.microsoft.com/microsoft-edge/webview2/concepts/distribution",
		"https://developer.microsoft.com/microsoft-edge/webview2/",
		"桌面壳与构建模板",
		"SPDX-License-Identifier: MIT",
		"APP_ASSOCIATE",
		"使用 NSIS 标准注册表指令自行实现",
		"runtime.js",
		"Go 模块",
		"前端运行时依赖",
		"Java Agent 第三方组件",
		"运行期第三方内容",
		"完整许可文本",
		"github.com/example/one v1.0.0 — LICENSE",
		"lucide-react 0.546.0 — LICENSE",
		"ASM 9.9.1 — LICENSE-ASM.txt",
		"Noto Sans SC 2.004 — OFL.txt",
		"licenses/go/github.com/example/one/LICENSE",
		"licenses/java/asm/LICENSE-ASM.txt",
		"licenses/java/noto-sans-sc/OFL.txt",
		"ISC AND MIT",
		"BSD-3-Clause、OFL-1.1",
	}
	for _, needle := range required {
		if !strings.Contains(content, needle) {
			t.Errorf("THIRD_PARTY_NOTICES.md 缺少必需内容：%q", needle)
		}
	}

	// 已移除来源不明的第三方文件关联宏，声明中不应继续出现其出处。
	if strings.Contains(content, "gist.github.com/nikku") || strings.Contains(content, "APP_ASSOCIATE 与 APP_UNASSOCIATE 宏改写自") {
		t.Error("第三方声明仍包含已移除的 nikku gist 宏来源")
	}

	// 许可全文必须逐字出现（含空行与标点）。
	if !strings.Contains(content, "Permission is hereby granted, free of charge, to any person obtaining a copy of the Software") {
		t.Error("MIT 许可全文未完整嵌入")
	}
	if !strings.Contains(content, "Neither the name of the copyright holders nor the names of its contributors") {
		t.Error("ASM BSD-3 许可全文未完整嵌入")
	}
}

// TestRenderNoticesFenceEscaping 验证正文含反引号围栏时不会破坏 Markdown 结构。
func TestRenderNoticesFenceEscaping(t *testing.T) {
	tricky := "前置文本\n```\ncode block\n```\n````\nfour ticks\n````\n结尾"
	goPath := "licenses/go/github.com/example/tricky/LICENSE"
	component := &Component{
		ID: "go/github.com/example/tricky", Group: "go",
		Name: "github.com/example/tricky", Version: "v0.0.1", License: "MIT",
		LicenseFiles: []string{goPath},
		files:        map[string][]byte{goPath: []byte(tricky)},
	}
	components := []*Component{component}
	files := map[string][]byte{goPath: []byte(tricky)}

	rendered, err := renderNotices(components, files)
	if err != nil {
		t.Fatal(err)
	}
	content := string(rendered)
	// 正文含 4 连反引号，围栏应为 5 个反引号。
	if !strings.Contains(content, "`````text\n") {
		t.Fatal("未使用长度足够的动态围栏")
	}
	if !strings.Contains(content, "````\nfour ticks\n````") {
		t.Fatal("正文反引号序列必须原样保留")
	}
}

// TestVerifyArtifacts 覆盖 -check 模式的一致/缺失/多余/篡改四类判定，且不写文件。
func TestVerifyArtifacts(t *testing.T) {
	components, files := fixtureComponents()
	sortComponents(components)
	manifestBytes, err := renderManifest(components)
	if err != nil {
		t.Fatal(err)
	}
	files["licenses/manifest.json"] = manifestBytes
	notices, err := renderNotices(components, files)
	if err != nil {
		t.Fatal(err)
	}
	artifacts := &Artifacts{Components: components, Files: files, Notices: notices}

	t.Run("一致时无差异", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 0 {
			t.Fatalf("期望无差异，实际：%v", diffs)
		}
	})

	t.Run("CRLF 检出不误报但内容篡改仍报错", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		// 模拟 core.autocrlf=true 在 Windows 检出时把全部文本产物转成 CRLF。
		err := filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil || info.IsDir() {
				return walkErr
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			crlf := bytes.ReplaceAll(normalized, []byte("\n"), []byte("\r\n"))
			return os.WriteFile(path, crlf, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 0 {
			t.Fatalf("纯 CRLF 行尾差异不应报不一致，实际：%v", diffs)
		}

		// 行尾归一化不得掩盖真实内容篡改。
		target := filepath.Join(root, "licenses", "go", "github.com", "example", "one", "LICENSE")
		original, _ := os.ReadFile(target)
		tampered := bytes.ReplaceAll(original, []byte("\r\n"), []byte("\n"))
		tampered = append(tampered, []byte("\r\nTAMPERED\r\n")...)
		if err := os.WriteFile(target, tampered, 0o644); err != nil {
			t.Fatal(err)
		}
		diffs, err = verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 1 || !strings.Contains(diffs[0], "内容不一致") {
			t.Fatalf("CRLF 下内容篡改仍应报 1 条不一致，实际：%v", diffs)
		}
	})

	t.Run("篡改许可文件报不一致且不修改磁盘", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, "licenses", "go", "github.com", "example", "one", "LICENSE")
		original, err := os.ReadFile(target)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, append(original, []byte("\nTAMPERED\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 1 || !strings.Contains(diffs[0], "内容不一致") {
			t.Fatalf("期望 1 条内容不一致，实际：%v", diffs)
		}
		onDisk, _ := os.ReadFile(target)
		if !bytes.Equal(onDisk, append(original, []byte("\nTAMPERED\n")...)) {
			t.Fatal("verify 不得写文件")
		}
	})

	t.Run("缺少产物报缺失", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(root, "licenses", "java", "asm", "LICENSE-ASM.txt")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 1 || !strings.Contains(diffs[0], "缺少产物") {
			t.Fatalf("期望 1 条缺失，实际：%v", diffs)
		}
	})

	t.Run("多余文件报多余", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		extra := filepath.Join(root, "licenses", "go", "stale-module", "LICENSE")
		if err := os.MkdirAll(filepath.Dir(extra), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(extra, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 1 || !strings.Contains(diffs[0], "多余文件") {
			t.Fatalf("期望 1 条多余文件，实际：%v", diffs)
		}
	})

	t.Run("声明文档篡改报不一致", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		noticesPath := filepath.Join(root, "THIRD_PARTY_NOTICES.md")
		if err := os.WriteFile(noticesPath, []byte("# changed"), 0o644); err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(diffs) != 1 || !strings.Contains(diffs[0], "THIRD_PARTY_NOTICES.md") {
			t.Fatalf("期望声明文档不一致，实际：%v", diffs)
		}
	})

	t.Run("licenses 目录整体缺失报全部缺失", func(t *testing.T) {
		root := t.TempDir()
		if err := writeArtifacts(root, artifacts); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(root, "licenses")); err != nil {
			t.Fatal(err)
		}
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			t.Fatal(err)
		}
		// manifest + 4 个许可文件共 5 个 licenses 产物；声明文档仍在磁盘且一致。
		if len(diffs) != 5 {
			t.Fatalf("期望 5 条缺失，实际 %d 条：%v", len(diffs), diffs)
		}
	})
}

// TestResolveNodePackageDir 验证 Node 风格逐级向上查找 node_modules。
func TestResolveNodePackageDir(t *testing.T) {
	root := t.TempDir()
	// 模拟 pnpm：a 位于虚拟存储目录，其依赖 b 在同级 node_modules 中。
	aDir := filepath.Join(root, ".pnpm", "a@1.0.0", "node_modules", "a")
	bDir := filepath.Join(root, ".pnpm", "a@1.0.0", "node_modules", "b")
	if err := os.MkdirAll(aDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bDir, "package.json"), []byte(`{"name":"b","version":"2.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	resolved, err := resolveNodePackageDir("b", aDir)
	if err != nil {
		t.Fatalf("从 a 解析 b 失败：%v", err)
	}
	if filepath.Clean(resolved) != filepath.Clean(bDir) {
		t.Fatalf("解析路径 = %s, want %s", resolved, bDir)
	}

	// 不存在的包应报错而不是静默返回空路径。
	if _, err := resolveNodePackageDir("missing-pkg", aDir); err == nil {
		t.Fatal("缺失包应返回错误")
	}
}

// TestSortedLicensePaths 验证排序辅助函数。
func TestSortedLicensePaths(t *testing.T) {
	component := &Component{LicenseFiles: []string{"b", "a", "c"}}
	got := sortedLicensePaths(component)
	want := []string{"a", "b", "c"}
	if !equalStringSlices(got, want) {
		t.Fatalf("sortedLicensePaths = %v, want %v", got, want)
	}
}

// equalStringSlices 比较两个字符串切片是否逐项相等。
func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
