package instance

import (
	"errors"
	"time"
)

// ClearEndedInstallationTasks 收起任务中心里已结束的实例安装记录。
//
// 只清除用于展示历史阶段（completed / failed / cancelled）的 InstallationStage，
// 不卸载实例、不删除文件，也不抹掉 failed 的 InstallationError：实例页仍能据此
// 提供重试入口。仍在 installing 的任务保持运行，但记录清理时间，使它稍后结束
// 时不再重新残留一条“已结束”阶段。返回实际收起的已结束记录数。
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
	nowMS := time.Now().UnixMilli()
	for _, id := range ids {
		item, getErr := s.getLocked(id)
		if getErr != nil {
			continue
		}
		if item.InstallationState == "installing" {
			if item.InstallationHistoryClearedAtMS != nowMS {
				item.InstallationHistoryClearedAtMS = nowMS
				if saveErr := s.saveLocked(item); saveErr != nil {
					return cleared, errors.New("清除部分实例安装记录失败")
				}
			}
			continue
		}
		if item.InstallationStage == nil {
			continue
		}
		switch item.InstallationStage.Phase {
		case installCompleted, installFailed, installCancelled:
		default:
			continue
		}
		item.InstallationStage = nil
		item.InstallationHistoryClearedAtMS = nowMS
		if saveErr := s.saveLocked(item); saveErr != nil {
			return cleared, errors.New("清除部分实例安装记录失败")
		}
		cleared++
	}
	return cleared, nil
}

// dismissTerminalStageIfCleared 在安装 worker 写入终态前应用用户清理截止时间。
// startedAtMS 是本次安装周期启动时间；清理时间不早于它时，终态阶段不再展示，
// 但安装状态、错误文案与重试能力保持不变。
func (item *Instance) dismissTerminalStageIfCleared(startedAtMS int64) {
	if startedAtMS > 0 && item.InstallationHistoryClearedAtMS >= startedAtMS {
		item.InstallationStage = nil
	}
}
