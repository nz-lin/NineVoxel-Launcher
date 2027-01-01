package loader

import (
	"context"

	"example.com/ninevoxel/launcher/internal/source"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// LoaderService exposes read-only loader catalog discovery to the frontend.
// Installation mutations remain on InstanceService so loader state and the
// instance manifest are updated atomically.
type LoaderService struct {
	selector *source.Selector
}

// NewWailsService 构造绑定到前端的加载器服务壳；selector 为组合根注入的共享来源选择器。
func NewWailsService(selector *source.Selector) application.Service {
	return application.NewService(&LoaderService{selector: selector})
}

// ListVersions returns official loader releases compatible with one Minecraft version.
func (s *LoaderService) ListVersions(req VersionListRequest) (VersionList, error) {
	result, appErr := ListVersions(context.Background(), req, s.selector)
	if appErr != nil {
		return VersionList{}, appErr
	}
	return result, nil
}
