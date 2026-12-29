package version

import "testing"

func TestMergeKeepsArtifactAndNativeVariantsOfSameCoordinate(t *testing.T) {
	root := t.TempDir()
	writeVersionMetadata(t, root, "parent", map[string]any{
		"id":        "parent",
		"type":      "release",
		"mainClass": "net.minecraft.client.main.Main",
		"libraries": []any{
			map[string]any{
				"name": "com.mojang:text2speech:1.12.4",
				"downloads": map[string]any{
					"artifact": map[string]any{
						"path": "com/mojang/text2speech/1.12.4/text2speech-1.12.4.jar",
						"url":  "https://libraries.minecraft.net/com/mojang/text2speech/1.12.4/text2speech-1.12.4.jar",
						"size": 12874,
						"sha1": "1111111111111111111111111111111111111111",
					},
				},
			},
			map[string]any{
				"name": "com.mojang:text2speech:1.12.4",
				"natives": map[string]any{
					"windows": "natives-windows",
				},
				"downloads": map[string]any{
					"artifact": map[string]any{
						"path": "com/mojang/text2speech/1.12.4/text2speech-1.12.4.jar",
						"url":  "https://libraries.minecraft.net/com/mojang/text2speech/1.12.4/text2speech-1.12.4.jar",
						"size": 12874,
						"sha1": "1111111111111111111111111111111111111111",
					},
					"classifiers": map[string]any{
						"natives-windows": map[string]any{
							"path": "com/mojang/text2speech/1.12.4/text2speech-1.12.4-natives-windows.jar",
							"url":  "https://libraries.minecraft.net/com/mojang/text2speech/1.12.4/text2speech-1.12.4-natives-windows.jar",
							"size": 4096,
							"sha1": "2222222222222222222222222222222222222222",
						},
					},
				},
			},
		},
	})
	writeVersionMetadata(t, root, "child", map[string]any{
		"id":           "child",
		"type":         "release",
		"mainClass":    "ChildMain",
		"inheritsFrom": "parent",
		"libraries":    []any{},
	})

	merged, _, _, appErr := loadInstallVersion(root, "child")
	if appErr != nil || merged == nil {
		t.Fatalf("加载版本失败: %v", appErr)
	}
	var count, nativeCount int
	for _, library := range merged.Libraries {
		if library.Name != "com.mojang:text2speech:1.12.4" {
			continue
		}
		count++
		if len(library.Natives) > 0 {
			nativeCount++
			if library.Downloads == nil || library.Downloads.Classifiers["natives-windows"].Path == "" {
				t.Fatalf("保留的 natives 条目缺少分类器下载信息: %+v", library)
			}
		}
	}
	if count != 2 || nativeCount != 1 {
		t.Fatalf("同一坐标的普通条目与 natives 条目都应保留：count=%d native=%d", count, nativeCount)
	}
}

func TestMergePicksHigherVersionForSameLibraryVariant(t *testing.T) {
	root := t.TempDir()
	writeVersionMetadata(t, root, "parent", map[string]any{
		"id":        "parent",
		"type":      "release",
		"mainClass": "net.minecraft.client.main.Main",
		"libraries": []any{
			map[string]any{
				"name": "org.ow2.asm:asm:9.6",
				"downloads": map[string]any{
					"artifact": map[string]any{
						"path": "org/ow2/asm/asm/9.6/asm-9.6.jar",
						"url":  "https://libraries.minecraft.net/org/ow2/asm/asm/9.6/asm-9.6.jar",
						"size": 100,
						"sha1": "1111111111111111111111111111111111111111",
					},
				},
			},
		},
	})
	writeVersionMetadata(t, root, "child", map[string]any{
		"id":           "child",
		"type":         "release",
		"mainClass":    "ChildMain",
		"inheritsFrom": "parent",
		"libraries": []any{
			map[string]any{
				"name": "org.ow2.asm:asm:9.10.1",
				"downloads": map[string]any{
					"artifact": map[string]any{
						"path": "org/ow2/asm/asm/9.10.1/asm-9.10.1.jar",
						"url":  "https://libraries.minecraft.net/org/ow2/asm/asm/9.10.1/asm-9.10.1.jar",
						"size": 100,
						"sha1": "2222222222222222222222222222222222222222",
					},
				},
			},
		},
	})

	merged, _, _, appErr := loadInstallVersion(root, "child")
	if appErr != nil || merged == nil {
		t.Fatalf("加载版本失败: %v", appErr)
	}
	if len(merged.Libraries) != 1 || merged.Libraries[0].Name != "org.ow2.asm:asm:9.10.1" {
		t.Fatalf("同一变体应只保留高版本: %+v", merged.Libraries)
	}
}
