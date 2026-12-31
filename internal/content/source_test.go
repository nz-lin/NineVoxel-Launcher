package content

import (
	"context"
	"testing"
)

type fakeContentSource struct{}

func (fakeContentSource) ID() string { return "fake" }

func (fakeContentSource) Search(context.Context, SourceEnv, SourceSearchRequest) (SourceSearchResponse, error) {
	return SourceSearchResponse{TotalHits: 1, Hits: []modrinthSearchHit{{ProjectID: "p1", Title: "示例"}}}, nil
}

func (fakeContentSource) Versions(context.Context, SourceEnv, SourceVersionQuery) ([]SourceVersion, error) {
	return nil, nil
}

func (fakeContentSource) ResolveFile(SourceVersion) (SourceFile, bool) { return SourceFile{}, false }

// TestContentSourceRegistry 验证内容仓库注册表默认包含 Modrinth 且可注册新来源。
func TestContentSourceRegistry(t *testing.T) {
	registry := NewSourceRegistry()
	if ids := registry.SourceIDs(); len(ids) != 1 || ids[0] != "modrinth" {
		t.Fatalf("默认应只注册 Modrinth：%v", ids)
	}
	if _, ok := registry.Source("modrinth"); !ok {
		t.Fatal("缺少 Modrinth 内置实现")
	}
	registry.Register(fakeContentSource{})
	if source, ok := registry.Source("fake"); !ok || source.ID() != "fake" {
		t.Fatalf("注册自定义来源失败：%+v %v", source, ok)
	}
	// 独立注册表可按 ID 选择默认仓库之外的实现。
	resp, err := func() (SourceSearchResponse, error) {
		src, _ := registry.Source("fake")
		return src.Search(context.Background(), SourceEnv{}, SourceSearchRequest{Kind: KindMod, GameVersion: "1.20.1", Loader: "fabric", Limit: 10})
	}()
	if err != nil || resp.TotalHits != 1 {
		t.Fatalf("自定义仓库调用失败：%+v err=%v", resp, err)
	}
}
