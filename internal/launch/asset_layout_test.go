package launch

import (
	"os"
	"path/filepath"
	"testing"
)

func writeAssetIndexFlagFixture(t *testing.T, root, id, body string) {
	t.Helper()
	dir := filepath.Join(root, dirAssets, "indexes")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, id+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGameAssetsDirectoryByLayout(t *testing.T) {
	gameRoot := t.TempDir()
	resourceRoot := t.TempDir()
	writeAssetIndexFlagFixture(t, resourceRoot, "legacy", `{"objects":{},"virtual":true}`)
	writeAssetIndexFlagFixture(t, resourceRoot, "pre-1.6", `{"objects":{},"map_to_resources":true}`)
	writeAssetIndexFlagFixture(t, resourceRoot, "1.7.10", `{"objects":{}}`)
	writeAssetIndexFlagFixture(t, resourceRoot, "both", `{"objects":{},"virtual":true,"map_to_resources":true}`)
	writeAssetIndexFlagFixture(t, resourceRoot, "broken", `{not json`)

	assetsRoot := filepath.Join(resourceRoot, dirAssets)
	cases := []struct {
		name string
		id   string
		want string
	}{
		{name: "1.6.4 legacy 虚拟布局", id: "legacy", want: filepath.Join(assetsRoot, "virtual", "legacy")},
		{name: "1.5.2 pre-1.6 映射到游戏目录", id: "pre-1.6", want: filepath.Join(gameRoot, "resources")},
		{name: "1.7.10 普通对象布局", id: "1.7.10", want: assetsRoot},
		{name: "同时声明时优先游戏目录 resources", id: "both", want: filepath.Join(gameRoot, "resources")},
		{name: "索引损坏时退回对象根", id: "broken", want: assetsRoot},
		{name: "索引不存在时退回对象根", id: "absent", want: assetsRoot},
		{name: "空索引标识退回对象根", id: "", want: assetsRoot},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := gameAssetsDirectory(gameRoot, resourceRoot, testCase.id); got != testCase.want {
				t.Errorf("gameAssetsDirectory(%q) = %q，期望 %q", testCase.id, got, testCase.want)
			}
		})
	}
}
