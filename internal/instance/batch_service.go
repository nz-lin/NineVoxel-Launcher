package instance

// BatchService 是批量操作子域服务：批量创建、批量更新与批量移入回收站。
//
// 子域服务共享进程内唯一的实例后端（数据库、锁与工作线程），对外只暴露本子域的方法，
// 可经 NewBatchService 用显式依赖独立构造并用假依赖单测。
type BatchService struct {
	backend *instanceBackend
}

// NewBatchService 用显式依赖独立构造批量操作子域服务。
func NewBatchService(deps Deps) *BatchService {
	return &BatchService{backend: newBackend(deps)}
}

// newBatchService 用共享后端构造子域服务（供 InstanceService 壳装配）。
func newBatchService(backend *instanceBackend) *BatchService {
	return &BatchService{backend: backend}
}

// BatchDeleteInstances 逐个把实例移入回收站。
//
// 复用单实例删除，保留取消安装、核心引用回收、选中项重建等既有语义。
// 运行中的实例会被跳过；其他实例继续处理，最终列表以数据库为准。
func (s *BatchService) BatchDeleteInstances(req BatchDeleteRequest) (BatchResult, error) {
	return s.backend.BatchDeleteInstances(req)
}

// BatchUpdateInstances 批量修改分组和/或收藏状态。
//
// 每个实例单独校验运行状态并落盘，某个实例失败不会回滚已成功的其他实例；
// 调用方必须展示逐项结果，不能把部分成功显示成全部成功。
func (s *BatchService) BatchUpdateInstances(req BatchUpdateRequest) (BatchResult, error) {
	return s.backend.BatchUpdateInstances(req)
}

// BatchCreateInstances 批量创建独立的实例壳并排队安装。
//
// 相同 (Minecraft 版本, 加载器, 加载器版本) 已存在时跳过，重复提交同一批次不会
// 重复堆积。创建失败只影响当前条目。为防一次性创建大量实例后同时跑几十个安装
// JVM，后台安装由两个 worker 逐个启动，每完成一个才开始下一个；下载仍共用全局队列。
func (s *BatchService) BatchCreateInstances(req BatchCreateRequest) (BatchCreateResult, error) {
	return s.backend.BatchCreateInstances(req)
}
