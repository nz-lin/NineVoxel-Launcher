package lwjgl2arm64

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func TestEnabledPlatformGate(t *testing.T) {
	origOS := hostGOOS
	t.Cleanup(func() { hostGOOS = origOS })

	hostGOOS = "darwin"
	if !Enabled() {
		t.Fatal("darwin 应支持 LWJGL2 arm64 方案")
	}
	hostGOOS = "windows"
	if Enabled() {
		t.Fatal("windows 不应启用")
	}
}

func TestMachOArchitectures(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 薄 arm64（小端 magic 0xFEEDFACF，cputype 0x0100000C 小端字节序）
	thinArm64 := make([]byte, 32)
	copy(thinArm64, []byte{0xcf, 0xfa, 0xed, 0xfe})
	binary.LittleEndian.PutUint32(thinArm64[4:8], 0x0100000C)
	archs, err := MachOArchitectures(write("java-arm64", thinArm64))
	if err != nil || !ArchitecturesContainARM64(archs) {
		t.Fatalf("薄 arm64 未识别: archs=%v err=%v", archs, err)
	}

	// 薄 x86_64
	thinX64 := make([]byte, 32)
	copy(thinX64, []byte{0xcf, 0xfa, 0xed, 0xfe})
	binary.LittleEndian.PutUint32(thinX64[4:8], 0x01000007)
	archs, err = MachOArchitectures(write("java-x64", thinX64))
	if err != nil || ArchitecturesContainARM64(archs) {
		t.Fatalf("薄 x86_64 识别错误: archs=%v err=%v", archs, err)
	}

	// fat（cafebabe，2 个切片：x86_64 在前，arm64 在后）
	fat := make([]byte, 8+2*20)
	binary.BigEndian.PutUint32(fat[0:4], 0xCAFEBABE)
	binary.BigEndian.PutUint32(fat[4:8], 2)
	binary.BigEndian.PutUint32(fat[8:12], 0x01000007)
	binary.BigEndian.PutUint32(fat[28:32], 0x0100000C)
	archs, err = MachOArchitectures(write("fat", fat))
	if err != nil || !ArchitecturesContainARM64(archs) || len(archs) != 2 {
		t.Fatalf("fat 通用二进制识别错误: archs=%v err=%v", archs, err)
	}

	if _, err := MachOArchitectures(write("script", []byte("#!/bin/sh\n"))); err == nil {
		t.Fatal("非 Mach-O 文件应返回错误")
	}
}

func TestGroupArtifactMatchingBoundaries(t *testing.T) {
	replaced := []string{
		"org.lwjgl.lwjgl:lwjgl:2.9.1",
		"org.lwjgl.lwjgl:lwjgl:2.9.3",
		"org.lwjgl.lwjgl:lwjgl_util:2.9.1",
		"org.lwjgl.lwjgl:lwjgl-platform:2.9.1",
		"net.java.jinput:jinput:2.0.5",
		"net.java.jinput:jinput-platform:2.0.5",
	}
	for _, coordinate := range replaced {
		if !IsReplacedGroupArtifact(coordinate) {
			t.Errorf("%s 应被识别为替换对象", coordinate)
		}
	}
	notReplaced := []string{
		"tv.twitch:twitch-platform:5.16",
		"org.lwjgl:lwjgl:3.3.3",
		"com.paulscode:librarylwjglopenal:20100824",
		"org.lwjgl.lwjgl:lwjgl-debug:2.9.1",
		"bad-coordinate",
	}
	for _, coordinate := range notReplaced {
		if IsReplacedGroupArtifact(coordinate) {
			t.Errorf("%s 不应被替换", coordinate)
		}
	}
}

func TestSpecsAndTargetPathsComplete(t *testing.T) {
	specs := Specs()
	if len(specs) != 5 {
		t.Fatalf("替换规格数量 = %d，期望 5", len(specs))
	}
	for _, spec := range specs {
		if spec.Artifact == nil && spec.NativeDownload == nil {
			t.Fatalf("%s 缺少下载描述", spec.Coordinate)
		}
		if spec.NativeDownload != nil && (spec.ClassifierKey == "" || len(spec.ExtractExclude) == 0) {
			t.Fatalf("%s natives 规格缺少 classifier 或 extract.exclude", spec.Coordinate)
		}
	}
	if !IsLegacyLWJGL2MainLibrary("org.lwjgl.lwjgl:lwjgl:2.9.1") || IsLegacyLWJGL2MainLibrary("org.lwjgl.lwjgl:lwjgl:3.3.3") {
		t.Fatal("LWJGL2 主库版本判断有误")
	}
}
