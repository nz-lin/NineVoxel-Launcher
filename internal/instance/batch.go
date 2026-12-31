package instance

import (
	"errors"
	"strings"

	"example.com/ninevoxel/launcher/internal/launch"
)

// BatchItemStatus 是批量操作中单个实例的结果分类。
const (
	BatchItemSucceeded = "succeeded"
	BatchItemSkipped   = "skipped"
	BatchItemFailed    = "failed"
)

// BatchUpdateRequest 是批量修改实例展示属性的请求。
//
// 只允许修改分组与收藏状态；nil 表示不修改该字段，不能用空请求绕过完整配置校验。
type BatchUpdateRequest struct {
	InstanceIDs []string `json:"instanceIds"`
	Partition   *string  `json:"partition,omitempty"`
	IsFavorite  *bool    `json:"isFavorite,omitempty"`
}

// BatchDeleteRequest 是批量移入实例回收站的请求。
type BatchDeleteRequest struct {
	InstanceIDs []string `json:"instanceIds"`
}

// BatchItemResult 是单个实例的批量操作结果。失败不会阻止其它实例继续处理。
type BatchItemResult struct {
	InstanceID string `json:"instanceId"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
}

// BatchResult 返回逐项结果与操作结束后的权威实例列表。
type BatchResult struct {
	Items []BatchItemResult `json:"items"`
	List  List              `json:"list"`
}

// normalizeBatchIDs 去重并保持调用方顺序；批量接口不接受空 ID。
func normalizeBatchIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errors.New("请选择要批量操作的实例")
	}
	seen := make(map[string]struct{}, len(ids))
	result := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, errors.New("批量操作包含无效的实例标识")
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result, nil
}

// BatchUpdateInstances 批量修改分组和/或收藏状态。
//
// 每个实例单独校验运行状态并落盘，某个实例失败不会回滚已成功的其他实例；
// 调用方必须展示逐项结果，不能把部分成功显示成全部成功。
func (s *instanceBackend) BatchUpdateInstances(req BatchUpdateRequest) (BatchResult, error) {
	ids, idsErr := normalizeBatchIDs(req.InstanceIDs)
	if idsErr != nil {
		return BatchResult{}, idsErr
	}
	if req.Partition == nil && req.IsFavorite == nil {
		return BatchResult{}, errors.New("请选择要批量修改的内容")
	}

	var targetPartition string
	if req.Partition != nil {
		targetPartition = normalizedPartition(*req.Partition)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return BatchResult{}, err
	}
	if req.Partition != nil {
		if err := s.requireGroupLocked(targetPartition); err != nil {
			return BatchResult{}, err
		}
	}

	result := BatchResult{Items: make([]BatchItemResult, 0, len(ids))}
	for _, id := range ids {
		item, getErr := s.getLocked(id)
		if getErr != nil {
			result.Items = append(result.Items, batchFailure(id, getErr))
			continue
		}
		if mutableErr := s.checkInstanceMutableLocked(id); mutableErr != nil {
			status := BatchItemFailed
			if errors.Is(mutableErr, launch.ErrInstanceRunning) {
				status = BatchItemSkipped
			}
			result.Items = append(result.Items, BatchItemResult{
				InstanceID: id, Status: status, Message: mutableErr.Error(),
			})
			continue
		}
		if req.IsFavorite != nil {
			item.IsFavorite = *req.IsFavorite
		}
		if req.Partition != nil {
			item.Partition = targetPartition
		}
		if saveErr := s.saveLocked(item); saveErr != nil {
			result.Items = append(result.Items, batchFailure(id, saveErr))
			continue
		}
		result.Items = append(result.Items, BatchItemResult{
			InstanceID: id, Status: BatchItemSucceeded,
		})
	}
	list, listErr := s.listLocked()
	if listErr != nil {
		return BatchResult{}, listErr
	}
	result.List = list
	return result, nil
}

// BatchDeleteInstances 逐个把实例移入回收站。
//
// 复用单实例删除，保留取消安装、核心引用回收、选中项重建等既有语义。
// 运行中的实例会被跳过；其他实例继续处理，最终列表以数据库为准。
func (s *instanceBackend) BatchDeleteInstances(req BatchDeleteRequest) (BatchResult, error) {
	ids, idsErr := normalizeBatchIDs(req.InstanceIDs)
	if idsErr != nil {
		return BatchResult{}, idsErr
	}
	result := BatchResult{Items: make([]BatchItemResult, 0, len(ids))}
	for _, id := range ids {
		// DeleteInstance 对已不存在的实例是幂等的；批量结果仍应如实标明“未找到”，
		// 不能让调用方把从未存在的 ID 当成刚刚成功删除。
		s.mu.Lock()
		lookupErr := s.openLocked()
		if lookupErr == nil {
			_, lookupErr = s.getLocked(id)
		}
		s.mu.Unlock()
		if lookupErr != nil {
			result.Items = append(result.Items, batchFailure(id, lookupErr))
			continue
		}
		_, deleteErr := s.DeleteInstance(IDRequest{InstanceID: id})
		if deleteErr != nil {
			status := BatchItemFailed
			if errors.Is(deleteErr, launch.ErrInstanceRunning) {
				status = BatchItemSkipped
			}
			result.Items = append(result.Items, BatchItemResult{
				InstanceID: id, Status: status, Message: deleteErr.Error(),
			})
			continue
		}
		result.Items = append(result.Items, BatchItemResult{
			InstanceID: id, Status: BatchItemSucceeded,
		})
	}
	list, listErr := s.ListInstances()
	if listErr != nil {
		return BatchResult{}, listErr
	}
	result.List = list
	return result, nil
}

func batchFailure(id string, err error) BatchItemResult {
	return BatchItemResult{InstanceID: id, Status: BatchItemFailed, Message: err.Error()}
}
