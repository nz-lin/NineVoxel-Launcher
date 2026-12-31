package instance

// CatalogService 是实例目录与配置子域服务：实例 CRUD、分组、选中项、版本补丁与版本目录管理。
//
// 子域服务共享进程内唯一的实例后端（数据库、锁与工作线程），对外只暴露本子域的方法，
// 可经 NewCatalogService 用显式依赖独立构造并用假依赖单测。
type CatalogService struct {
	backend *instanceBackend
}

// NewCatalogService 用显式依赖独立构造实例目录与配置子域服务。
func NewCatalogService(deps Deps) *CatalogService {
	return &CatalogService{backend: newBackend(deps)}
}

// newCatalogService 用共享后端构造子域服务（供 InstanceService 壳装配）。
func newCatalogService(backend *instanceBackend) *CatalogService {
	return &CatalogService{backend: backend}
}

// DeleteVersionPatch 删除实例的版本声明覆盖，恢复核心声明。
func (s *CatalogService) DeleteVersionPatch(req IDRequest) (VersionPatchDocument, error) {
	return s.backend.DeleteVersionPatch(req)
}

// ReadVersionPatch 读取实例当前的版本声明覆盖。
func (s *CatalogService) ReadVersionPatch(req IDRequest) (VersionPatchDocument, error) {
	return s.backend.ReadVersionPatch(req)
}

// SaveVersionPatch 保存实例当前的版本声明覆盖。
//
// 写入前必须通过 launch 的合并校验：语法正确但语义非法的补丁会让实例
// 直接无法启动，不能等到下次启动才发现。
func (s *CatalogService) SaveVersionPatch(req SaveVersionPatchRequest) (VersionPatchDocument, error) {
	return s.backend.SaveVersionPatch(req)
}

func (s *CatalogService) CreateInstance(c Config) (Instance, error) {
	return s.backend.CreateInstance(c)
}

// CreateInstanceGroup 创建一个新的实例分组。
func (s *CatalogService) CreateInstanceGroup(req CreateInstanceGroupRequest) (InstanceGroupList, error) {
	return s.backend.CreateInstanceGroup(req)
}

// DeleteInstance moves the instance and its files into the instance recycle bin.
//
// 正在安装的实例会先取消下载并等待安装协程退出，再归档目录；
// 这样用户不必等安装完成就能移除实例。
func (s *CatalogService) DeleteInstance(req IDRequest) (List, error) {
	return s.backend.DeleteInstance(req)
}

// DeleteInstanceGroup 删除分组；非空分组必须把实例迁移到目标分组。
func (s *CatalogService) DeleteInstanceGroup(req DeleteInstanceGroupRequest) (InstanceGroupList, error) {
	return s.backend.DeleteInstanceGroup(req)
}

// ListInstanceGroups 返回所有实例分组。
func (s *CatalogService) ListInstanceGroups() (InstanceGroupList, error) {
	return s.backend.ListInstanceGroups()
}

func (s *CatalogService) ListInstances() (List, error) {
	return s.backend.ListInstances()
}

// OpenInstanceFolder resolves the backend-owned game directory before opening it.
func (s *CatalogService) OpenInstanceFolder(req IDRequest) error {
	return s.backend.OpenInstanceFolder(req)
}

func (s *CatalogService) SelectInstance(req IDRequest) (List, error) {
	return s.backend.SelectInstance(req)
}

func (s *CatalogService) UpdateInstance(req UpdateRequest) (Instance, error) {
	return s.backend.UpdateInstance(req)
}
