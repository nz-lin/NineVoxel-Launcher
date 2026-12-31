package mcmeta

import (
	"errors"
	"path"
	"strings"

	"example.com/ninevoxel/launcher/internal/libresolve"
)

// ErrInvalidCoordinate 表示 Maven 坐标缺段或含路径穿越风险，无法推导路径。
var ErrInvalidCoordinate = errors.New("mcmeta: invalid maven coordinate")

// MavenJarPath 由 Maven 坐标推导仓库内相对路径（不含 libraries/ 前缀）。
//
// 支持 group:artifact:version[:classifier][@ext]，输出 POSIX 分隔符：
// groupPath/artifact/version/artifact-version[-classifier].jar。
// 任何一段含路径分隔符都视为非法，避免坐标本身构成路径穿越。
func MavenJarPath(coordinate string) (string, error) {
	coord := libresolve.ParseCoordinate(coordinate)
	if coord.GroupArtifact == "" || coord.Version == "" {
		return "", ErrInvalidCoordinate
	}
	group, artifact, ok := strings.Cut(coord.GroupArtifact, ":")
	if !ok || group == "" || artifact == "" {
		return "", ErrInvalidCoordinate
	}
	if strings.ContainsAny(group+artifact+coord.Version+coord.Classifier, `/\`) {
		return "", ErrInvalidCoordinate
	}
	fileName := artifact + "-" + coord.Version
	if coord.Classifier != "" {
		fileName += "-" + coord.Classifier
	}
	return path.Join(
		strings.ReplaceAll(group, ".", "/"),
		artifact,
		coord.Version,
		fileName+".jar",
	), nil
}
