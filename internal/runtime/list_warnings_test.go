package runtime

import (
	"context"
	"testing"
	"time"
)

// TestRunProbeSessionDoesNotEmitAggregateEmptyWarning 验证本机探测不再输出
// 「启动器尚未安装任何运行时」聚合告警：探测候选不含已下载运行时，在这里判断会误报。
func TestRunProbeSessionDoesNotEmitAggregateEmptyWarning(t *testing.T) {
	oldLocal := svc.deps.LocalJavaPaths
	oldPreferred := svc.deps.PreferredJavaPath
	t.Cleanup(func() {
		svc.deps.LocalJavaPaths = oldLocal
		svc.deps.PreferredJavaPath = oldPreferred
	})
	svc.deps.LocalJavaPaths = func() []string { return nil }
	svc.deps.PreferredJavaPath = func() string { return "" }

	probe := svc.runProbeSession(time.Now())
	if len(probe.Items) != 0 {
		t.Fatalf("候选为空时探测结果应为空，实际 %d 条", len(probe.Items))
	}
	for _, warning := range probe.Warnings {
		if warning.Code == ErrorCodeRuntimeNotFound {
			t.Fatalf("探测结果不应携带空态聚合告警：%+v", probe.Warnings)
		}
	}
}

// TestListRuntimesWarningsFollowMergedItems 验证聚合空态告警与合并后的 Items 严格同口径。
func TestListRuntimesWarningsFollowMergedItems(t *testing.T) {
	newRuntimeInstallFixture(t, defaultRuntimeFiles())

	emptyList, appErr := svc.listRuntimesWithInstalled()
	if appErr != nil {
		t.Fatalf("读取空列表失败：%v", appErr)
	}
	if len(emptyList.Items) != 0 {
		t.Fatalf("初始列表应为空，实际 %d 条", len(emptyList.Items))
	}
	if len(emptyList.Warnings) != 1 || emptyList.Warnings[0].Code != ErrorCodeRuntimeNotFound {
		t.Fatalf("合并后为空时应带 1 条 RUNTIME_NOT_FOUND_001 提示，实际 %+v", emptyList.Warnings)
	}

	// 只安装运行时、不绑定任何本机 Java（截图场景）：items 非空且告警清空。
	ctx := context.Background()
	if _, appErr := svc.installRuntime(ctx, InstallRuntimeRequest{
		Component:     runtimeTestComponent,
		AcceptLicense: true,
	}); appErr != nil {
		t.Fatalf("安装运行时失败：%v", appErr)
	}

	oldLocal := svc.deps.LocalJavaPaths
	oldPreferred := svc.deps.PreferredJavaPath
	t.Cleanup(func() {
		svc.deps.LocalJavaPaths = oldLocal
		svc.deps.PreferredJavaPath = oldPreferred
	})
	svc.deps.LocalJavaPaths = func() []string { return nil }
	svc.deps.PreferredJavaPath = func() string { return "" }

	probe := svc.runProbeSession(time.Now())
	if len(probe.Items) != 0 {
		t.Fatalf("本机候选为空时 detect items 应为空，实际 %d", len(probe.Items))
	}

	list, appErr := svc.listRuntimesWithInstalled()
	if appErr != nil {
		t.Fatalf("读取合并列表失败：%v", appErr)
	}
	if len(list.Items) != 1 {
		t.Fatalf("合并后应包含 1 个已下载运行时，实际 %d", len(list.Items))
	}
	if len(list.Warnings) != 0 {
		t.Fatalf("已有已安装运行时不应再提示未安装任何运行时，实际 %+v", list.Warnings)
	}
}
