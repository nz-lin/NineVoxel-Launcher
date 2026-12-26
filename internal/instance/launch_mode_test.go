package instance

import (
	"testing"

	"example.com/ninevoxel/launcher/internal/launch"
)

// TestResolveLaunchConfigReturnsMemoryAndJVMModes 验证 instance.json 中的自定义
// 内存/JVM 模式与值会进入启动配置，而不是在解析层丢失为默认 global。
func TestResolveLaunchConfigReturnsMemoryAndJVMModes(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, err := s.CreateInstance(testConfig("自定义模式"))
	if err != nil {
		t.Fatal(err)
	}
	item.MemoryMode = launch.MemoryCustom
	item.MemoryMB = 4096
	item.JVMMode = launch.JVMCustom
	item.JVMArgs = "-XX:+UseG1GC"
	if err := s.saveLocked(item); err != nil {
		t.Fatal(err)
	}
	config, err := ResolveLaunchConfig(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if config.MemoryMode != launch.MemoryCustom || config.MemoryMB != 4096 {
		t.Fatalf("实例自定义内存未进入 LaunchConfig: %+v", config)
	}
	if config.JVMMode != launch.JVMCustom || config.JVMArgs != "-XX:+UseG1GC" {
		t.Fatalf("实例自定义 JVM 未进入 LaunchConfig: %+v", config)
	}
}
