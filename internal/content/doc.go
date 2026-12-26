// Package content 管理实例级的可插拔内容：模组、光影包与资源包。
//
// 设计目标：
//   - 内容文件只落在实例自己的 .minecraft 目录中（mods、shaderpacks、resourcepacks），
//     不进入共享核心，也不修改版本清单与 SQLite 索引。
//   - 模组的启用/停用通过文件名后缀 .disabled 切换；资源包与光影包的启用状态
//     写回 Minecraft 的 options.txt 与 Iris 的 config/iris.properties。
//   - 删除先把文件移入实例内 .minecraft/.nv-content-trash，再由用户自行清理。
//   - Modrinth 搜索与安装只信任 api.modrinth.com 返回的版本元数据，下载文件必须
//     通过 SHA-512 与大小校验后才落盘，依赖只自动安装 required 类型。
//
// 与相邻包的关系：
//   - internal/instance 负责实例清单与核心安装，本包只读取 instance.json 获取
//     实例的 Minecraft 版本与加载器，不反向修改实例配置。
//   - internal/platform 提供系统/环境变量代理解析，因此用户设置的 HTTP_PROXY
//     对 Modrinth API 与文件下载同样生效。
package content
