// Package libresolve 提供版本库归一化的共享规则。
//
// 安装、清单、校验与启动都必须使用同一套身份与版本裁决规则，否则同一条库
// 在安装时被当成重复项丢弃、启动时又被当成独立项保留，就会表现为“清单完整
// 但启动失败”。本包只处理纯数据规则，不读写文件、不访问网络。
package libresolve

import (
	"encoding/json"
	"strings"
)

// Coordinate 是 Maven 坐标中参与身份判定的部分。
type Coordinate struct {
	// GroupArtifact 为 groupId:artifactId。
	GroupArtifact string
	// Version 为版本号；缺失时为空。
	Version string
	// Classifier 为坐标自带的 classifier（第四段），没有时为空。
	Classifier string
}

// ParseCoordinate 拆分 Maven 坐标。
//
// 只按冒号拆分合法的 group:artifact:version[:classifier][@ext]。无法识别时
// 返回 GroupArtifact 为空坐标，由调用方保留原条目而不是错误合并。
func ParseCoordinate(name string) Coordinate {
	name = strings.TrimSpace(name)
	if at := strings.IndexByte(name, '@'); at >= 0 {
		name = name[:at]
	}
	parts := strings.Split(name, ":")
	if len(parts) < 3 || parts[0] == "" || parts[1] == "" {
		return Coordinate{}
	}
	coord := Coordinate{
		GroupArtifact: parts[0] + ":" + parts[1],
		Version:       parts[2],
	}
	if len(parts) > 3 {
		coord.Classifier = parts[3]
	}
	return coord
}

// VariantKey 返回不含版本号的变体身份。
//
// payload 区分普通库、旧式 natives 声明、独立 classifier 等载荷；rulesKey
// 区分平台规则不同的条目。同 key 的不同版本才允许互相裁决。
func VariantKey(name, payload, rulesKey string) string {
	coord := ParseCoordinate(name)
	if coord.GroupArtifact == "" {
		// 无法识别的坐标不与其他条目合并。
		return "raw:" + name
	}
	if coord.Classifier != "" {
		payload += "|classifier:" + coord.Classifier
	}
	return coord.GroupArtifact + "|" + payload + "|" + rulesKey
}

// RulesKey 把版本 JSON 中的 rules 规整为比较用的键。
//
// 空数组、null 与缺失规则视为同一语义（全平台适用）。无法解析的 JSON 原样
// 作为键，避免误合并两个规则不同的条目。
func RulesKey(raw []byte) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == "[]" {
		return ""
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return trimmed
	}
	normalized, err := json.Marshal(value)
	if err != nil {
		return trimmed
	}
	return string(normalized)
}

// CompareVersions 比较两个版本号，返回 -1 / 0 / 1。
//
// 采用与 Maven 接近的分段规则：数字段按数值比较，字母段按预发布/正式版次序
// 比较；缺少的后缀视为正式版。该函数只用于同一 groupId:artifactId 的不同版本
// 裁决，不用于 Minecraft 版本排序。
func CompareVersions(left, right string) int {
	if left == right {
		return 0
	}
	a := tokenizeVersion(left)
	b := tokenizeVersion(right)
	for i := 0; ; i++ {
		if i >= len(a) && i >= len(b) {
			return 0
		}
		var ta, tb versionToken
		if i < len(a) {
			ta = a[i]
			ta.present = true
		}
		if i < len(b) {
			tb = b[i]
			tb.present = true
		}
		if cmp := compareVersionToken(ta, tb); cmp != 0 {
			return cmp
		}
	}
}

type versionToken struct {
	present bool
	numeric bool
	value   string
}

func tokenizeVersion(value string) []versionToken {
	value = strings.ToLower(strings.TrimSpace(value))
	var tokens []versionToken
	var current strings.Builder
	var currentNumeric bool
	flush := func() {
		if current.Len() == 0 {
			return
		}
		tokens = append(tokens, versionToken{numeric: currentNumeric, value: current.String(), present: true})
		current.Reset()
	}
	for _, r := range value {
		isDigit := r >= '0' && r <= '9'
		isLetter := r >= 'a' && r <= 'z'
		if !isDigit && !isLetter {
			flush()
			continue
		}
		if current.Len() > 0 && currentNumeric != isDigit {
			flush()
		}
		currentNumeric = isDigit
		current.WriteRune(r)
	}
	flush()
	return tokens
}

func compareVersionToken(a, b versionToken) int {
	if !a.present && !b.present {
		return 0
	}
	if a.present && a.numeric && b.present && b.numeric {
		return compareNumericStrings(a.value, b.value)
	}
	if a.present && a.numeric {
		// 数字段代表更细的版本，大于同位置的预发布后缀。
		if !b.present || qualifierRank(b.value) < qualifierRank("") {
			return 1
		}
		return 1
	}
	if b.present && b.numeric {
		return -1
	}
	ra := qualifierRank(tokenValue(a))
	rb := qualifierRank(tokenValue(b))
	if ra != rb {
		if ra < rb {
			return -1
		}
		return 1
	}
	return strings.Compare(tokenValue(a), tokenValue(b))
}

func tokenValue(token versionToken) string {
	if !token.present {
		return ""
	}
	return token.value
}

func qualifierRank(value string) int {
	switch value {
	case "":
		return 0
	case "alpha", "a":
		return -5
	case "beta", "b":
		return -4
	case "milestone", "m":
		return -3
	case "snapshot":
		return -2
	case "rc", "cr":
		return -1
	case "final", "ga", "release":
		return 0
	case "sp":
		return 1
	default:
		return -1
	}
}

func compareNumericStrings(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return strings.Compare(a, b)
}
