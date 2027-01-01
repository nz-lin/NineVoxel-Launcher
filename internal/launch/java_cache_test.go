package launch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidateJavaPathReusesUnchangedExecutable(t *testing.T) {
	dir := t.TempDir()
	name := "fake-java"
	if os.PathSeparator == '\\' {
		name += ".exe"
	}
	javaPath := filepath.Join(dir, name)
	if err := os.WriteFile(javaPath, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}

	originalProbe := runJavaVersionForValidation
	calls := 0
	runJavaVersionForValidation = func(string) (*javaVersionProbe, []string, *Error) {
		calls++
		return &javaVersionProbe{
			output:    "openjdk version \"21.0.13\" 2026-10-20 LTS\nOpenJDK Runtime Environment (build 21.0.13+2-LTS)",
			firstLine: "openjdk version \"21.0.13\" 2026-10-20 LTS",
		}, nil, nil
	}
	t.Cleanup(func() { runJavaVersionForValidation = originalProbe })

	first := testSvc.validateJavaPath(javaPath)
	if !first.Valid || first.MajorVersion != 21 {
		t.Fatalf("首次校验应通过并识别 Java 21：%+v", first)
	}
	second := testSvc.validateJavaPath(javaPath)
	if !second.Valid || second.MajorVersion != 21 {
		t.Fatalf("缓存命中结果异常：%+v", second)
	}
	if calls != 1 {
		t.Fatalf("文件未变化时 java -version 应只执行 1 次，实际 %d 次", calls)
	}

	// 修改文件内容与 mtime 必须让缓存失效，重新探测。
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(javaPath, []byte("fake-updated"), 0o755); err != nil {
		t.Fatal(err)
	}
	third := testSvc.validateJavaPath(javaPath)
	if !third.Valid || third.MajorVersion != 21 {
		t.Fatalf("更新后的文件应重新校验通过：%+v", third)
	}
	if calls != 2 {
		t.Fatalf("文件更新后应重新执行 java -version，实际累计 %d 次", calls)
	}
}
