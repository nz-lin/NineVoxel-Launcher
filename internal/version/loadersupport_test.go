package version

import "testing"

func TestVersionSummaryUsesBuildTimeLoaderSupport(t *testing.T) {
	if item := toVersionSummary(manifestVersion{id: "1.5.2"}, false); !item.LoaderSupport.Known ||
		len(item.LoaderSupport.Supported) != 1 || item.LoaderSupport.Supported[0] != "forge" {
		t.Fatalf("1.5.2 列表条目应携带 Forge 能力，实际 %+v", item.LoaderSupport)
	}
	if item := toVersionSummary(manifestVersion{id: "1.5.1"}, false); !item.LoaderSupport.Known ||
		item.LoaderSupport.Blocked["forge"] != "forge_legacy_unsupported" {
		t.Fatalf("1.5.1 列表条目应说明 Forge 老版本不支持，实际 %+v", item.LoaderSupport)
	}
	if item := toVersionSummary(manifestVersion{id: "99.0-future"}, false); item.LoaderSupport.Known ||
		len(item.LoaderSupport.Supported) != 0 {
		t.Fatalf("未收录的新版本应标记为未知且不预填支持项，实际 %+v", item.LoaderSupport)
	}
}
