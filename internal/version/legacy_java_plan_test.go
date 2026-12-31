package version

import (
	"strings"
	"testing"
)

// TestLegacyReleaseGetsJavaBaselineWithoutBlockingInstall 验证 1.6.4 这类
// 官方 JSON 没有 javaVersion 的旧正式版得到 Java 8 基线，并能生成安装计划。
func TestLegacyReleaseGetsJavaBaselineWithoutBlockingInstall(t *testing.T) {
	root := setupTestDataRoot(t)
	document := planFixtureDocument("1.6.4")
	delete(document, "javaVersion")
	writeVersionMetadata(t, root, "1.6.4", document)

	plan, appErr := buildInstallPlan(root, "1.6.4")
	if appErr != nil {
		t.Fatalf("构建 1.6.4 安装计划失败: %v", appErr)
	}
	if plan.JavaVersion.Major != 8 || plan.JavaVersion.Source != "legacy" {
		t.Fatalf("1.6.4 应获得旧版 Java 8 基线，实际 %+v", plan.JavaVersion)
	}
	for _, warning := range plan.Warnings {
		if warning.Code == WarningJavaVersionUnknown {
			t.Fatalf("已确定旧版基线时不应保留 Java 未知告警: %+v", plan.Warnings)
		}
	}

	prepared, err := svc.PrepareInstallation("1.6.4")
	if err != nil {
		t.Fatalf("1.6.4 安装计划不应被 Java 要求阻断: %v", err)
	}
	if prepared.JavaMajor != 8 {
		t.Fatalf("安装进度使用的 JavaMajor = %d，期望 8", prepared.JavaMajor)
	}
}

// TestUnknownJavaRequirementDoesNotBlockInstallation 验证无法确定 Java 版本
// 的自定义/未知版本仍保留告警，但不会阻止纯资源下载；真正的下载缺陷仍阻断。
func TestUnknownJavaRequirementDoesNotBlockInstallation(t *testing.T) {
	root := setupTestDataRoot(t)
	document := planFixtureDocument("custom-unknown-java")
	delete(document, "javaVersion")
	writeVersionMetadata(t, root, "custom-unknown-java", document)

	plan, appErr := buildInstallPlan(root, "custom-unknown-java")
	if appErr != nil {
		t.Fatalf("构建安装计划失败: %v", appErr)
	}
	if plan.JavaVersion.Major != 0 || plan.JavaVersion.Source != "unknown" {
		t.Fatalf("无法识别的版本不应猜测 Java 要求，实际 %+v", plan.JavaVersion)
	}
	requireWarningCode(t, plan.Warnings, WarningJavaVersionUnknown)
	if _, err := svc.PrepareInstallation("custom-unknown-java"); err != nil {
		t.Fatalf("Java 未知不应单独阻断安装: %v", err)
	}

	// 真正缺少客户端下载的版本仍必须拒绝安装。
	incomplete := planFixtureDocument("incomplete-no-client")
	delete(incomplete, "downloads")
	delete(incomplete, "javaVersion")
	writeVersionMetadata(t, root, "incomplete-no-client", incomplete)
	if _, err := svc.PrepareInstallation("incomplete-no-client"); err == nil || !strings.Contains(err.Error(), "版本安装计划不完整") {
		t.Fatalf("缺少客户端下载仍应拒绝安装，实际 err=%v", err)
	}
}
