package app

import (
	"testing"

	"example.com/ninevoxel/launcher/internal/instance"
	"example.com/ninevoxel/launcher/internal/launch"
)

// TestInstanceToLaunchConfigPreservesMemoryAndJVMModes 防止装配映射遗漏
// MemoryMode/JVMMode：遗漏时真实启动会忽略实例自定义内存与 JVM 参数。
func TestInstanceToLaunchConfigPreservesMemoryAndJVMModes(t *testing.T) {
	source := instance.LaunchConfig{
		GameDirectory: "/game", CoreDirectory: "/game-core", MCVersion: "1.20.1",
		MemoryMode: launch.MemoryCustom, MemoryMB: 4096,
		JVMMode: launch.JVMCustom, JVMArgs: "-XX:+UseG1GC",
		JavaMode: launch.JavaCustom, CustomJavaPath: "/java", Installed: true,
	}
	mapped := instanceToLaunchConfig(source)
	if mapped.MemoryMode != launch.MemoryCustom || mapped.MemoryMB != 4096 {
		t.Fatalf("内存模式/值未透传: %+v", mapped)
	}
	if mapped.JVMMode != launch.JVMCustom || mapped.JVMArgs != "-XX:+UseG1GC" {
		t.Fatalf("JVM 模式/参数未透传: %+v", mapped)
	}
	if mapped.CoreDirectory != "/game-core" || mapped.JavaMode != launch.JavaCustom || mapped.CustomJavaPath != "/java" {
		t.Fatalf("核心/Java 配置未透传: %+v", mapped)
	}
}
