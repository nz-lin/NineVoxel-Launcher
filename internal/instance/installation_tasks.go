package instance

import "errors"

// ClearEndedInstallationTasks 收起任务中心里已结束的实例安装记录。
//
// 只清除用于展示历史阶段（completed / failed / cancelled）的 InstallationStage，
// 不卸载实例、不删除文件，也不抹掉 failed 的 InstallationError：实例页仍能据此
// 提供重试入口。仍在 installing 的任务保持不变。返回实际收起的记录数。
func (s *InstanceService) ClearEndedInstallationTasks() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return 0, err
	}
	rows, err := s.db.Query(`SELECT id FROM instances ORDER BY created_at_ms DESC, id`)
	if err != nil {
		return 0, errors.New("读取实例安装任务失败")
	}
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			_ = rows.Close()
			return 0, errors.New("读取实例安装任务失败")
		}
		ids = append(ids, id)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		_ = rows.Close()
		return 0, errors.New("读取实例安装任务失败")
	}
	_ = rows.Close()

	cleared := 0
	for _, id := range ids {
		item, getErr := s.getLocked(id)
		if getErr != nil {
			continue
		}
		if item.InstallationState == "installing" || item.InstallationStage == nil {
			continue
		}
		switch item.InstallationStage.Phase {
		case installCompleted, installFailed, installCancelled:
		default:
			continue
		}
		item.InstallationStage = nil
		if saveErr := s.saveLocked(item); saveErr != nil {
			return cleared, errors.New("清除部分实例安装记录失败")
		}
		cleared++
	}
	return cleared, nil
}
