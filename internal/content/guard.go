package content

import "errors"

// InstanceRunningWriteMessage 是实例运行中拒绝写入时对用户展示的统一文案，
// 与 launch / instance 侧保持一致。
const InstanceRunningWriteMessage = "实例正在运行，退出游戏后才能修改内容。"

// ErrInstanceRunning 是 content 包拒绝写入的哨兵错误。
//
// 由 content 自行定义而不是引用 launch：content 只需要「实例是否活跃」与
// 对应的拒绝语义，不应为此依赖整个启动子系统。
var ErrInstanceRunning = errors.New(InstanceRunningWriteMessage)

// InstanceActivity 是内容写入前置检查所需的最小能力：
// ActiveState 返回实例当前状态，active 表示处于启动生命周期。
type InstanceActivity interface {
	ActiveState(instanceID string) (state string, active bool)
}

// ActivityFunc 把普通函数适配为 InstanceActivity。
type ActivityFunc func(instanceID string) (state string, active bool)

// ActiveState 实现 InstanceActivity。
func (f ActivityFunc) ActiveState(instanceID string) (string, bool) { return f(instanceID) }

// instanceActivity 是包内可变注入点，默认视为空闲（仅测试/离线场景）。
var instanceActivity ActivityFunc = func(string) (string, bool) { return "", false }

// SetInstanceActivity 由装配层注入启动子系统的实例活跃查询。
func SetInstanceActivity(activity InstanceActivity) {
	if activity == nil {
		instanceActivity = func(string) (string, bool) { return "", false }
		return
	}
	instanceActivity = func(instanceID string) (string, bool) {
		return activity.ActiveState(instanceID)
	}
}

// CheckInstanceMutable 检查实例是否允许写入；运行或正在启动/退出时拒绝。
func CheckInstanceMutable(instanceID string) error {
	if _, active := instanceActivity(instanceID); active {
		return ErrInstanceRunning
	}
	return nil
}
