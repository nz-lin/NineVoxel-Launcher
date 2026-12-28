package loadercap

import "testing"

func TestSnapshotUsesBuildTimeLoaderCapabilities(t *testing.T) {
	forge152, known := Lookup("1.5.2")
	if !known || len(forge152.Loaders) != 1 || forge152.Loaders[0] != "forge" {
		t.Fatalf("1.5.2 能力快照应只支持 Forge，实际 known=%v capability=%+v", known, forge152)
	}
	if forge152.Blocked["fabric"] != BlockNoOfficialBuild {
		t.Fatalf("1.5.2 应记录 Fabric 官方无构建，实际 %+v", forge152.Blocked)
	}

	if supported, known := Supports("1.5.1", "forge"); !known || supported {
		t.Fatalf("1.5.1 应为已知版本且明确不支持 Forge，实际 supported=%v known=%v", supported, known)
	}
	if supported, known := Supports("1.5.2", "forge"); !known || !supported {
		t.Fatalf("1.5.2 应支持 Forge，实际 supported=%v known=%v", supported, known)
	}
	if _, known := Lookup("99.0-future"); known {
		t.Fatal("未收录的新版本必须按未知处理，不能伪装成不支持")
	}
}

func TestLookupReturnsDefensiveCopy(t *testing.T) {
	first, _ := Lookup("1.5.2")
	first.Loaders[0] = "vanilla"
	first.Blocked["fabric"] = "changed"

	second, _ := Lookup("1.5.2")
	if second.Loaders[0] != "forge" || second.Blocked["fabric"] != BlockNoOfficialBuild {
		t.Fatalf("调用方修改查询结果不应污染内置快照，实际 %+v", second)
	}
}
