package instance

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

const (
	maxBatchCreateInstances = 5000
	batchInstallConcurrency = 2
)

const (
	// BatchCreateCreated 表示实例目录、清单与索引均已创建，安装已排队。
	BatchCreateCreated = "created"
	// BatchCreateSkipped 表示同一游戏版本与加载器组合已经存在或在本次请求中重复。
	BatchCreateSkipped = "skipped"
	// BatchCreateFailed 表示创建该实例失败；其它条目不受影响。
	BatchCreateFailed = "failed"
)

// BatchCreateRequest 是批量新建实例的入参。
//
// Items 已由前端解析成明确的 Minecraft 版本、加载器与加载器版本；后端不猜测
// “最新版”，仍逐项走与单个新建相同的配置校验。
type BatchCreateRequest struct {
	Items []Config `json:"items"`
}

// BatchCreateItemResult 是批量新建的逐项结果。
type BatchCreateItemResult struct {
	Index         int    `json:"index"`
	Name          string `json:"name"`
	MCVersion     string `json:"mcVersion"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion"`
	Status        string `json:"status"`
	InstanceID    string `json:"instanceId"`
	Message       string `json:"message"`
}

// BatchCreateResult 汇总创建结果。安装是随后在后台逐批开始的，进度仍由实例列表表示。
type BatchCreateResult struct {
	Items   []BatchCreateItemResult `json:"items"`
	Created int                     `json:"created"`
	Skipped int                     `json:"skipped"`
	Failed  int                     `json:"failed"`
}

// BatchCreateInstances 批量创建独立的实例壳并排队安装。
//
// 相同 (Minecraft 版本, 加载器, 加载器版本) 已存在时跳过，重复提交同一批次不会
// 重复堆积。创建失败只影响当前条目。为防一次性创建大量实例后同时跑几十个安装
// JVM，后台安装由两个 worker 逐个启动，每完成一个才开始下一个；下载仍共用全局队列。
func (s *instanceBackend) BatchCreateInstances(req BatchCreateRequest) (BatchCreateResult, error) {
	result := BatchCreateResult{Items: []BatchCreateItemResult{}}
	if len(req.Items) == 0 {
		return result, errors.New("请至少选择一个要创建的实例")
	}
	if len(req.Items) > maxBatchCreateInstances {
		return result, fmt.Errorf("一次最多新建 %d 个实例，请缩小版本或加载器范围", maxBatchCreateInstances)
	}

	s.mu.Lock()
	if err := s.openLocked(); err != nil {
		s.mu.Unlock()
		return result, err
	}
	targets, names, err := s.batchExistingLocked()
	if err != nil {
		s.mu.Unlock()
		return result, err
	}
	createdIDs := make([]string, 0, len(req.Items))
	for index, raw := range req.Items {
		entry := BatchCreateItemResult{
			Index: index, Name: strings.TrimSpace(raw.Name), MCVersion: strings.TrimSpace(raw.MCVersion),
			Loader: strings.TrimSpace(raw.Loader), LoaderVersion: strings.TrimSpace(raw.LoaderVersion),
		}
		configValue, configErr := validConfig(raw)
		if configErr != nil {
			entry.Status, entry.Message = BatchCreateFailed, configErr.Error()
			result.Failed++
			result.Items = append(result.Items, entry)
			continue
		}
		entry.Name, entry.MCVersion, entry.Loader, entry.LoaderVersion = configValue.Name, configValue.MCVersion, configValue.Loader, configValue.LoaderVersion
		key := batchTargetKey(configValue)
		if targets[key] {
			entry.Status, entry.Message = BatchCreateSkipped, "已存在相同游戏版本与加载器的实例"
			result.Skipped++
			result.Items = append(result.Items, entry)
			continue
		}
		if err := s.requireGroupLocked(configValue.Partition); err != nil {
			entry.Status, entry.Message = BatchCreateFailed, err.Error()
			result.Failed++
			result.Items = append(result.Items, entry)
			continue
		}
		configValue.Name = uniqueBatchInstanceName(configValue.Name, names)
		item, createErr := s.createInstanceLocked(configValue)
		if createErr != nil {
			entry.Status, entry.Message = BatchCreateFailed, createErr.Error()
			result.Failed++
			result.Items = append(result.Items, entry)
			continue
		}
		targets[key] = true
		entry.Name, entry.InstanceID = item.Name, item.ID
		entry.Status = BatchCreateCreated
		result.Created++
		result.Items = append(result.Items, entry)
		createdIDs = append(createdIDs, item.ID)
	}
	if len(createdIDs) > 0 {
		s.queueBatchInstallationsLocked(createdIDs)
	}
	s.mu.Unlock()
	return result, nil
}

// batchExistingLocked 读取当前活跃实例的目标组合与名称，供跳过重复及名称去重。
func (s *instanceBackend) batchExistingLocked() (map[string]bool, map[string]bool, error) {
	targets := make(map[string]bool)
	names := make(map[string]bool)
	rows, err := s.db.Query(`SELECT config_json FROM instances`)
	if err != nil {
		return nil, nil, errors.New("读取已有实例失败")
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if scanErr := rows.Scan(&raw); scanErr != nil {
			return nil, nil, errors.New("读取已有实例失败")
		}
		var configValue Config
		if jsonErr := json.Unmarshal([]byte(raw), &configValue); jsonErr != nil {
			continue
		}
		normalized, normalizeErr := validConfig(configValue)
		if normalizeErr != nil {
			continue
		}
		targets[batchTargetKey(normalized)] = true
		names[normalized.Name] = true
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, nil, errors.New("读取已有实例失败")
	}
	return targets, names, nil
}

func batchTargetKey(configValue Config) string {
	return configValue.MCVersion + "\x00" + configValue.Loader + "\x00" + configValue.LoaderVersion
}

func uniqueBatchInstanceName(base string, used map[string]bool) string {
	candidate := base
	if !used[candidate] {
		used[candidate] = true
		return candidate
	}
	for suffix := 2; ; suffix++ {
		tag := fmt.Sprintf(" (%d)", suffix)
		runes := []rune(base)
		limit := 80 - len([]rune(tag))
		if len(runes) > limit {
			runes = runes[:limit]
		}
		candidate = string(runes) + tag
		if !used[candidate] {
			used[candidate] = true
			return candidate
		}
	}
}

// queueBatchInstallationsLocked 启动有界后台安装协调器，调用方必须持有 s.mu。
//
// 协调器自身计入 s.workers，进程关闭时随其它安装 worker 一起等待；尚未开始的
// 实例保持 not_installed，之后可在实例列表单独重试，不会被误标成安装失败。
func (s *instanceBackend) queueBatchInstallationsLocked(ids []string) {
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		jobs := make(chan string)
		var workers sync.WaitGroup
		workerCount := min(batchInstallConcurrency, len(ids))
		for range workerCount {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for id := range jobs {
					if s.ctx.Err() != nil {
						continue
					}
					if _, err := s.installInstance(IDRequest{InstanceID: id}, false); err != nil {
						continue
					}
					s.mu.Lock()
					done := s.installDone[id]
					s.mu.Unlock()
					if done != nil {
						select {
						case <-done:
						case <-s.ctx.Done():
						}
					}
				}
			}()
		}
		for _, id := range ids {
			if s.ctx.Err() != nil {
				break
			}
			jobs <- id
		}
		close(jobs)
		workers.Wait()
	}()
}
