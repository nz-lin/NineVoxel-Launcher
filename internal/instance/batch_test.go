package instance

import (
	"strings"
	"testing"
)

func TestBatchUpdateInstancesPersistsGroupAndFavorite(t *testing.T) {
	s := testService(t)
	first, err := s.CreateInstance(testConfig("批量一"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateInstance(testConfig("批量二"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateInstanceGroup(CreateInstanceGroupRequest{Name: "待整理"}); err != nil {
		t.Fatal(err)
	}
	group := "待整理"
	favorite := true
	result, err := s.BatchUpdateInstances(BatchUpdateRequest{
		InstanceIDs: []string{first.ID, second.ID, first.ID},
		Partition:   &group,
		IsFavorite:  &favorite,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 2 {
		t.Fatalf("重复实例应去重，得到 %+v", result.Items)
	}
	for _, item := range result.Items {
		if item.Status != BatchItemSucceeded || item.Message != "" {
			t.Fatalf("批量更新应成功: %+v", item)
		}
	}
	if len(result.List.Items) != 2 {
		t.Fatalf("结果应带回操作后的完整列表: %+v", result.List)
	}
	for _, item := range result.List.Items {
		if item.Partition != group || !item.IsFavorite {
			t.Fatalf("批量属性未应用: %+v", item)
		}
		// 未指定的字段必须保持原值。
		if item.MemoryMode != first.MemoryMode || item.MemoryMB != first.MemoryMB {
			t.Fatalf("批量更新不应改动其它配置: %+v", item)
		}
	}

	reopened := &instanceBackend{root: s.root}
	defer reopened.ServiceShutdown()
	persisted, listErr := reopened.ListInstances()
	if listErr != nil {
		t.Fatal(listErr)
	}
	for _, item := range persisted.Items {
		if item.Partition != group || !item.IsFavorite {
			t.Fatalf("重开后批量属性丢失: %+v", item)
		}
	}
}

func TestBatchUpdateInstancesValidatesRequestBeforeWriting(t *testing.T) {
	s := testService(t)
	first, err := s.CreateInstance(testConfig("校验"))
	if err != nil {
		t.Fatal(err)
	}
	favorite := true
	if _, err := s.BatchUpdateInstances(BatchUpdateRequest{IsFavorite: &favorite}); err == nil {
		t.Fatal("空实例列表应被拒绝")
	}
	if _, err := s.BatchUpdateInstances(BatchUpdateRequest{InstanceIDs: []string{first.ID}}); err == nil {
		t.Fatal("未指定修改字段应被拒绝")
	}
	missingGroup := "不存在的分组"
	if _, err := s.BatchUpdateInstances(BatchUpdateRequest{
		InstanceIDs: []string{first.ID}, Partition: &missingGroup,
	}); err == nil {
		t.Fatal("不存在的目标分组应被拒绝")
	}
	list, err := s.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if list.Items[0].Partition != defaultInstanceGroup || list.Items[0].IsFavorite {
		t.Fatalf("校验失败不应产生部分写入: %+v", list.Items[0])
	}
}

func TestBatchUpdateInstancesReportsPerItemResultsAndSkipsRunning(t *testing.T) {
	s := testService(t)
	running, err := s.CreateInstance(testConfig("运行中"))
	if err != nil {
		t.Fatal(err)
	}
	normal, err := s.CreateInstance(testConfig("可修改"))
	if err != nil {
		t.Fatal(err)
	}
	original := launchActiveState
	launchActiveState = func(id string) (string, bool) {
		if id == running.ID {
			return "running", true
		}
		return "", false
	}
	t.Cleanup(func() { launchActiveState = original })

	favorite := true
	result, err := s.BatchUpdateInstances(BatchUpdateRequest{
		InstanceIDs: []string{running.ID, "inst-missing", normal.ID},
		IsFavorite:  &favorite,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 3 {
		t.Fatalf("应返回逐项结果: %+v", result.Items)
	}
	if result.Items[0].Status != BatchItemSkipped || result.Items[0].Message != InstanceRunningWriteMessage {
		t.Fatalf("运行中实例应跳过并给出原因: %+v", result.Items[0])
	}
	if result.Items[1].Status != BatchItemFailed || result.Items[1].Message == "" {
		t.Fatalf("不存在的实例应失败并给出原因: %+v", result.Items[1])
	}
	if result.Items[2].Status != BatchItemSucceeded {
		t.Fatalf("普通实例应修改成功: %+v", result.Items[2])
	}
	for _, item := range result.List.Items {
		switch item.ID {
		case running.ID:
			if item.IsFavorite {
				t.Fatal("运行中实例不应被修改")
			}
		case normal.ID:
			if !item.IsFavorite {
				t.Fatal("其余实例应继续修改成功")
			}
		}
	}
}

func TestBatchDeleteInstancesMovesToTrashAndSkipsRunning(t *testing.T) {
	s := testService(t)
	running, err := s.CreateInstance(testConfig("运行中"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.CreateInstance(testConfig("删除一"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateInstance(testConfig("删除二"))
	if err != nil {
		t.Fatal(err)
	}
	original := launchActiveState
	launchActiveState = func(id string) (string, bool) {
		return "running", id == running.ID
	}
	t.Cleanup(func() { launchActiveState = original })

	result, err := s.BatchDeleteInstances(BatchDeleteRequest{
		InstanceIDs: []string{running.ID, first.ID, second.ID, "inst-missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 4 {
		t.Fatalf("应返回逐项结果: %+v", result.Items)
	}
	if result.Items[0].Status != BatchItemSkipped || result.Items[0].Message != InstanceRunningWriteMessage {
		t.Fatalf("运行中实例应跳过: %+v", result.Items[0])
	}
	if result.Items[1].Status != BatchItemSucceeded || result.Items[2].Status != BatchItemSucceeded {
		t.Fatalf("普通实例应移入回收站: %+v", result.Items)
	}
	if result.Items[3].Status != BatchItemFailed || !strings.Contains(result.Items[3].Message, "不存在") {
		t.Fatalf("不存在的实例应失败并给出原因: %+v", result.Items[3])
	}
	if len(result.List.Items) != 1 || result.List.Items[0].ID != running.ID {
		t.Fatalf("只有运行中实例应保留在列表: %+v", result.List.Items)
	}
	trash, err := s.ListInstanceTrash()
	if err != nil {
		t.Fatal(err)
	}
	if len(trash.Items) != 2 {
		t.Fatalf("两个成功删除的实例都应可还原，实际 %+v", trash.Items)
	}
	for _, item := range trash.Items {
		if item.InstanceID != first.ID && item.InstanceID != second.ID {
			t.Fatalf("回收站出现不应删除的实例: %+v", item)
		}
	}
}
