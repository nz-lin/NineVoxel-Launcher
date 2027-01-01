package launch

// testSvc 是 launch 包单测共享的启动模块实例。
//
// W2-7 把原包级状态（supervisor、缓存、解析器接缝）收进 Module 后，单测统一通过该实例
// 访问状态与业务方法；需要独立状态的用例可在用例内用 t.Cleanup 恢复对应字段。
var testSvc = New(Resolvers{})
