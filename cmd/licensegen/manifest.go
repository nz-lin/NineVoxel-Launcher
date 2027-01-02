package main

import (
	"bytes"
	"encoding/json"
)

// manifestSchemaVersion 是 licenses/manifest.json 的当前 schema 版本。
const manifestSchemaVersion = 1

// renderManifest 按固定字段顺序与 2 空格缩进渲染 manifest.json。
//
// 输出为 UTF-8、LF、末尾带一个换行；不转义 HTML 字符，保证中文 note 与
// 路径按原文输出。组件顺序由 sortComponents 预先固定。
func renderManifest(components []*Component) ([]byte, error) {
	manifest := Manifest{
		SchemaVersion: manifestSchemaVersion,
		Components:    components,
	}

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(manifest); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
