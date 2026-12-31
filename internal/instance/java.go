package instance

import (
	"errors"

	"example.com/ninevoxel/launcher/internal/launch"
)

// 本文件提供「启动前 Java 就绪检查」的后端入口。
//
// 为什么不在新增实例时检查：创建实例只需要版本与配置，游戏资源安装也可以
// 在没有任何 Java 的情况下完成（原版与 Fabric 安装不需要 Java）。真正被阻塞
// 的是启动那一刻，而且只有启动时版本声明（javaVersion.majorVersion）已经
// 就位，才能给出「你需要 Java 21」这种可操作的信息。
//
// 检查逻辑放在 launch 包，与真正的启动共用同一份优先级；本文件只做服务包装。

// JavaReadinessRequest 是启动前检查的入参。
type JavaReadinessRequest struct {
	// InstanceID 是要启动的实例。
	InstanceID string `json:"instanceId"`
}

// CheckLaunchJava 检查实例启动所需的 Java 是否可用。
//
// 返回 Ready=false 时界面应弹出「安装或指定 Java」的对话框，并用
// RequiredJavaMajor 预选要下载的大版本。它不是错误：缺 Java 是可预期的、
// 用户可自行解决的状态。
func (s *InstanceService) CheckLaunchJava(req JavaReadinessRequest) (launch.JavaReadiness, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return launch.JavaReadiness{}, errors.New("实例服务已关闭")
	}
	// 只读解析器直接检查实例清单，避免为 Java 预检初始化 SQLite 或触发列表核验。
	if s.javaReadiness == nil {
		return launch.JavaReadiness{}, errors.New("启动模块尚未接入，无法检查 Java 可用性")
	}
	readiness, launchErr := s.javaReadiness(req.InstanceID)
	if launchErr != nil {
		return launch.JavaReadiness{}, launchErr
	}
	return readiness, nil
}
