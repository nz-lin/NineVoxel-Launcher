package runtime

import "testing"

// TestPickExactRuntimeForMajorStrictSelection 验证启动严格策略：8/17/21 并存时
// 只选择与要求完全相等的大版本；要求大版本缺失时返回空，不静默用更高版本。
func TestPickExactRuntimeForMajorStrictSelection(t *testing.T) {
	candidates := []runtimeCandidate{
		{id: "java-8", major: 8, full: "1.8.0_401"},
		{id: "java-17", major: 17, full: "17.0.9"},
		{id: "java-21", major: 21, full: "21.0.13"},
	}
	if got := pickExactRuntimeForMajor(candidates, "", 8); got != "java-8" {
		t.Fatalf("Java 8 要求应选 java-8，实际 %q", got)
	}
	if got := pickExactRuntimeForMajor(candidates, "", 17); got != "java-17" {
		t.Fatalf("Java 17 要求应选 java-17，实际 %q", got)
	}
	if got := pickExactRuntimeForMajor(candidates, "", 21); got != "java-21" {
		t.Fatalf("Java 21 要求应选 java-21，实际 %q", got)
	}
	// 只有 21 时要求 17 必须返回空，绝不能回退到更高的 21。
	only21 := []runtimeCandidate{{id: "java-21", major: 21, full: "21.0.13"}}
	if got := pickExactRuntimeForMajor(only21, "java-21", 17); got != "" {
		t.Fatalf("缺少 Java 17 时不得用 Java 21 替代，实际返回 %q", got)
	}
	if got := pickExactRuntimeForMajor(only21, "java-21", 8); got != "" {
		t.Fatalf("缺少 Java 8 时不得用 Java 21 替代，实际返回 %q", got)
	}
}
