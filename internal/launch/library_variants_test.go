package launch

import "testing"

func TestMergeKeepsSameCoordinateArtifactAndNativesVariants(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "parent", `{
		"id":"parent","type":"release","mainClass":"net.minecraft.client.main.Main",
		"libraries":[
			{"name":"com.mojang:text2speech:1.12.4","downloads":{"artifact":{"path":"com/mojang/text2speech/1.12.4/text2speech-1.12.4.jar","size":100}}},
			{"name":"com.mojang:text2speech:1.12.4","natives":{"windows":"natives-windows"},
			 "downloads":{"artifact":{"path":"com/mojang/text2speech/1.12.4/text2speech-1.12.4.jar","size":100},
			 "classifiers":{"natives-windows":{"path":"com/mojang/text2speech/1.12.4/text2speech-1.12.4-natives-windows.jar","size":10}}}}
		]
	}`)
	writeVersionJSON(t, root, "child", `{
		"id":"child","type":"release","mainClass":"ChildMain","inheritsFrom":"parent","libraries":[]
	}`)

	outcome := loadMergedVersion(root, "child")
	if outcome.merged == nil {
		t.Fatalf("合并失败：%q", outcome.reason)
	}
	var count, nativeCount int
	for _, library := range outcome.merged.Libraries {
		if library.Name != "com.mojang:text2speech:1.12.4" {
			continue
		}
		count++
		if len(library.Natives) > 0 {
			nativeCount++
		}
	}
	if count != 2 || nativeCount != 1 {
		t.Fatalf("普通条目与 natives 条目都应保留：count=%d native=%d", count, nativeCount)
	}
}

func TestMergePicksHigherVersionForSameLibraryVariant(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "parent", `{
		"id":"parent","type":"release","mainClass":"net.minecraft.client.main.Main",
		"libraries":[
			{"name":"org.ow2.asm:asm:9.6","downloads":{"artifact":{"path":"org/ow2/asm/asm/9.6/asm-9.6.jar","size":100}}}
		]
	}`)
	writeVersionJSON(t, root, "child", `{
		"id":"child","type":"release","mainClass":"ChildMain","inheritsFrom":"parent",
		"libraries":[
			{"name":"org.ow2.asm:asm:9.10.1","downloads":{"artifact":{"path":"org/ow2/asm/asm/9.10.1/asm-9.10.1.jar","size":100}}}
		]
	}`)

	outcome := loadMergedVersion(root, "child")
	if outcome.merged == nil {
		t.Fatalf("合并失败：%q", outcome.reason)
	}
	if len(outcome.merged.Libraries) != 1 || outcome.merged.Libraries[0].Name != "org.ow2.asm:asm:9.10.1" {
		t.Fatalf("同一变体应只保留高版本: %+v", outcome.merged.Libraries)
	}
}
