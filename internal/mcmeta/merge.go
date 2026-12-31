package mcmeta

import (
	"strings"

	"example.com/ninevoxel/launcher/internal/libresolve"
)

// UpsertLibrary 按变体身份裁决一条库条目并写入列表。
//
// 规则（与安装侧、启动侧一致）：
//   - 空坐标条目不参与合并，直接追加；
//   - 同变体键下高版本替换低版本；
//   - 同版本保留先出现的条目（继承链中子版本先于父版本）。
//
// 参数 name 返回条目的 Maven 坐标，variantKey 返回不含版本号的变体身份，
// clone 做深拷贝避免父子版本共享可变字段。泛型让 launch/version 两侧的
// 不同 DTO 共用同一段裁决逻辑，避免修复只落在一侧。
func UpsertLibrary[T any](
	list []T,
	incoming T,
	name func(T) string,
	variantKey func(T) string,
	clone func(T) T,
) []T {
	if strings.TrimSpace(name(incoming)) == "" {
		return append(list, clone(incoming))
	}
	key := variantKey(incoming)
	incomingVersion := libresolve.ParseCoordinate(name(incoming)).Version
	for index := range list {
		if strings.TrimSpace(name(list[index])) == "" || variantKey(list[index]) != key {
			continue
		}
		existingVersion := libresolve.ParseCoordinate(name(list[index])).Version
		if libresolve.CompareVersions(incomingVersion, existingVersion) > 0 {
			list[index] = clone(incoming)
		}
		return list
	}
	return append(list, clone(incoming))
}

// LibraryPayload 返回库的载荷类别（natives / plain），用于变体键。
func LibraryPayload(nativesLen int) string {
	if nativesLen > 0 {
		return "natives"
	}
	return "plain"
}
