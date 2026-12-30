package lwjgl2arm64

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

const (
	cpuTypeX86   uint32 = 7
	cpuTypeX8664 uint32 = 0x01000007
	cpuTypeARM   uint32 = 12
	cpuTypeARM64 uint32 = 0x0100000C
)

// MachOArchitectures 读取 Mach-O 二进制包含的架构切片名称（如 "arm64"、"x86_64"）。
//
// 支持薄 Mach-O（32/64 位、大小端）与 universal/fat 二进制（fat32/fat64，大端）。
// 非 Mach-O 文件、过短或截断的文件返回错误。
func MachOArchitectures(path string) ([]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var header [8]byte
	if _, err := file.ReadAt(header[:], 0); err != nil {
		return nil, errors.New("文件过短，不是有效的 Mach-O 二进制")
	}

	cpus := make([]uint32, 0, 2)
	switch magic := binary.BigEndian.Uint32(header[0:4]); magic {
	case 0xCFFAEDFE, 0xCEFAEDFE: // 小端薄 Mach-O（磁盘字节 cf fa ed fe）
		cpus = append(cpus, binary.LittleEndian.Uint32(header[4:8]))
	case 0xFEEDFACF, 0xFEEDFACE: // 大端薄 Mach-O（磁盘字节 fe ed fa cf）
		cpus = append(cpus, binary.BigEndian.Uint32(header[4:8]))
	case 0xCAFEBABE, 0xCAFEBABF: // fat 二进制（大端头）
		fat64 := magic == 0xCAFEBABF
		entrySize := int64(20)
		if fat64 {
			entrySize = 32
		}
		nFat := binary.BigEndian.Uint32(header[4:8])
		if nFat == 0 || nFat > 64 {
			return nil, errors.New("Mach-O fat 架构数量异常")
		}
		buf := make([]byte, int64(nFat)*entrySize)
		if _, err := file.ReadAt(buf, 8); err != nil {
			return nil, errors.New("Mach-O fat 头不完整")
		}
		for i := int64(0); i < int64(nFat); i++ {
			entry := buf[i*entrySize : (i+1)*entrySize]
			cpus = append(cpus, binary.BigEndian.Uint32(entry[0:4]))
		}
	default:
		return nil, errors.New("不是 Mach-O 二进制")
	}

	names := make([]string, 0, len(cpus))
	seen := make(map[string]bool, len(cpus))
	for _, cpu := range cpus {
		name := machOCPUName(cpu)
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names, nil
}

// ArchitecturesContainARM64 判断架构列表是否包含 arm64。
func ArchitecturesContainARM64(architectures []string) bool {
	for _, arch := range architectures {
		if arch == "arm64" {
			return true
		}
	}
	return false
}

func machOCPUName(cpu uint32) string {
	switch cpu {
	case cpuTypeARM64:
		return "arm64"
	case cpuTypeX8664:
		return "x86_64"
	case cpuTypeARM:
		return "arm"
	case cpuTypeX86:
		return "i386"
	default:
		return fmt.Sprintf("cpu:0x%x", cpu)
	}
}
