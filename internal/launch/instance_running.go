package launch

import "errors"

// InstanceRunningWriteMessage 是运行中拒绝写入时对用户展示的统一文案。
const InstanceRunningWriteMessage = "实例正在运行，退出游戏后才能修改内容。"

// ErrInstanceRunning 是实例处于启动生命周期（preparing…running/stopping）时
// 拒绝写入操作的共享哨兵错误，instance 与 content 两侧统一通过 errors.Is 判断。
var ErrInstanceRunning = errors.New(InstanceRunningWriteMessage)
