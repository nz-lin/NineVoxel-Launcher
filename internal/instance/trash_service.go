package instance

// TrashService 是回收站与对账子域服务：回收站列表、恢复、彻底删除与清空。
//
// 子域服务共享进程内唯一的实例后端（数据库、锁与工作线程），对外只暴露本子域的方法，
// 可经 NewTrashService 用显式依赖独立构造并用假依赖单测。
type TrashService struct {
	backend *instanceBackend
}

// NewTrashService 用显式依赖独立构造回收站与对账子域服务。
func NewTrashService(deps Deps) *TrashService {
	return &TrashService{backend: newBackend(deps)}
}

// newTrashService 用共享后端构造子域服务（供 InstanceService 壳装配）。
func newTrashService(backend *instanceBackend) *TrashService {
	return &TrashService{backend: backend}
}

func (s *TrashService) DeleteInstancePermanently(req TrashIDRequest) (TrashList, error) {
	return s.backend.DeleteInstancePermanently(req)
}

func (s *TrashService) EmptyInstanceTrash() (TrashList, error) {
	return s.backend.EmptyInstanceTrash()
}

func (s *TrashService) ListInstanceTrash() (TrashList, error) {
	return s.backend.ListInstanceTrash()
}

func (s *TrashService) RestoreInstanceFromTrash(req TrashIDRequest) (List, error) {
	return s.backend.RestoreInstanceFromTrash(req)
}
