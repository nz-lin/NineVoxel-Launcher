// Package main 提供 NineVoxel Launcher 第三方许可产物生成器。
//
// 生成器从三个来源收集随发行物分发的许可文本：
//
//   - Go 侧：读取 `go mod edit -json` 的全部 Require 模块，复制模块顶层
//     许可类文件，并按 GOOS=windows/darwin/linux 下 `go list -deps` 的实际
//     链接包目录收集祖先目录中的嵌套许可文件；
//   - 前端侧：仅从 frontend/package.json 的 dependencies 出发，按 Node 解析
//     规则遍历生产依赖闭包，复制各包根部许可文件；
//   - Java 侧：从覆盖层 Agent Jar 内提取 META-INF/LICENSE-ASM.txt 与
//     META-INF/LICENSE-NotoSansSC.txt。
//
// 产物为 licenses/ 目录（含 manifest.json）与根目录 THIRD_PARTY_NOTICES.md，
// 二者均为生成文件，禁止手工编辑。`-check` 模式只校验已提交产物是否与重新
// 生成结果一致，不一致时以非零状态退出且不写任何文件，供 CI 与 Taskfile
// 的 check:licenses 任务使用。
//
// 本包只依赖 Go 标准库与本机 go 命令；不得读取 frontend/dist 等构建产物。
package main
