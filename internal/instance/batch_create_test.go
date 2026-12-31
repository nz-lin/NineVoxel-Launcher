package instance

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func waitForBatchInstalled(t *testing.T, s *instanceBackend, count int) []Instance {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.mu.Lock()
		list, err := s.listLocked()
		if err != nil {
			s.mu.Unlock()
			t.Fatal(err)
		}
		rawItems := make([]Instance, 0, len(list.Items))
		for _, listed := range list.Items {
			item, getErr := s.getLocked(listed.ID)
			if getErr != nil {
				s.mu.Unlock()
				t.Fatal(getErr)
			}
			rawItems = append(rawItems, item)
		}
		s.mu.Unlock()
		installed := 0
		for _, item := range rawItems {
			if item.InstallationState == "installed" {
				installed++
			}
		}
		if installed >= count {
			return rawItems
		}
		if time.Now().After(deadline) {
			for _, item := range rawItems {
				t.Logf("batch item state=%s progress=%v stage=%+v", item.InstallationState, item.InstallationProgress, item.InstallationStage)
			}
			t.Fatalf("等待批量安装完成超时：期望 %d 个 installed，实际 %d", count, installed)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestBatchCreateSkipsExistingAndNormalizesNames(t *testing.T) {
	s := testService(t)
	s.installer = func(context.Context, Instance) error { return nil }
	existing, err := s.CreateInstance(testConfig("批量模板"))
	if err != nil {
		t.Fatal(err)
	}
	sameTarget := testConfig("另一个名字")
	duplicateInBatch := testConfig("1.20.1 原版")
	duplicateInBatch.MCVersion = "1.20.1"
	sameNameDifferentVersion := testConfig("批量模板")
	sameNameDifferentVersion.MCVersion = "1.20.1"
	differentVersion := testConfig("1.20.2 原版")
	differentVersion.MCVersion = "1.20.2"
	invalid := testConfig("")
	result, createErr := s.BatchCreateInstances(BatchCreateRequest{Items: []Config{
		sameTarget,
		sameNameDifferentVersion,
		duplicateInBatch,
		differentVersion,
		invalid,
	}})
	if createErr != nil {
		t.Fatal(createErr)
	}
	if result.Created != 2 || result.Skipped != 2 || result.Failed != 1 || len(result.Items) != 5 {
		t.Fatalf("批量结果分类不符: %+v", result)
	}
	if result.Items[0].Status != BatchCreateSkipped || result.Items[1].Status != BatchCreateCreated || result.Items[1].Name != "批量模板 (2)" {
		t.Fatalf("已存在目标应跳过，同名不同版本应自动改名: %+v", result.Items[:2])
	}
	if result.Items[2].Status != BatchCreateSkipped || result.Items[3].Status != BatchCreateCreated || result.Items[4].Status != BatchCreateFailed {
		t.Fatalf("批内重复与非法条目结果不符: %+v", result.Items[2:])
	}
	items := waitForBatchInstalled(t, s, 2)
	if len(items) != 3 {
		t.Fatalf("原有1个+批量新建2个，共3个，实际 %d", len(items))
	}
	for _, item := range items {
		if item.ID == existing.ID {
			continue
		}
		if item.InstallationState != "installed" {
			t.Fatalf("批量后台安装应自动完成: %+v", item)
		}
	}

	again, againErr := s.BatchCreateInstances(BatchCreateRequest{Items: []Config{sameTarget, testConfig("1.20.1 原版")}})
	if againErr != nil || again.Created != 0 || again.Skipped != 2 {
		t.Fatalf("重复提交应全部跳过: result=%+v err=%v", again, againErr)
	}
}

func TestBatchCreateInstallersAreBounded(t *testing.T) {
	s := testService(t)
	started := make(chan string, 5)
	release := make(chan struct{})
	var active, peak atomic.Int32
	s.installer = func(_ context.Context, item Instance) error {
		current := active.Add(1)
		for {
			old := peak.Load()
			if current <= old || peak.CompareAndSwap(old, current) {
				break
			}
		}
		started <- item.ID
		<-release
		active.Add(-1)
		return nil
	}
	items := make([]Config, 0, 5)
	for _, version := range []string{"1.19.2", "1.19.4", "1.20.1", "1.20.4", "1.21.1"} {
		item := testConfig(version)
		item.MCVersion = version
		items = append(items, item)
	}
	result, err := s.BatchCreateInstances(BatchCreateRequest{Items: items})
	if err != nil || result.Created != 5 {
		t.Fatalf("批量创建失败: result=%+v err=%v", result, err)
	}
	for index := 0; index < batchInstallConcurrency; index++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("批量后台安装未启动")
		}
	}
	select {
	case <-started:
		t.Fatal("同时运行的批量安装超过限制")
	case <-time.After(80 * time.Millisecond):
	}
	close(release)
	if got := peak.Load(); got > batchInstallConcurrency || got < 1 {
		t.Fatalf("批量安装并发峰值=%d，应受限于 %d", got, batchInstallConcurrency)
	}
	installedItems := waitForBatchInstalled(t, s, 5)
	s.workers.Wait()
	for _, item := range installedItems {
		if item.InstallationState != "installed" {
			t.Fatalf("排队安装最终应完成: %+v", item)
		}
	}
}

func TestBatchCreateRejectsEmptyAndOversizedRequests(t *testing.T) {
	s := testService(t)
	if _, err := s.BatchCreateInstances(BatchCreateRequest{}); err == nil || !strings.Contains(err.Error(), "至少选择") {
		t.Fatalf("空批次应拒绝: %v", err)
	}
	items := make([]Config, maxBatchCreateInstances+1)
	if _, err := s.BatchCreateInstances(BatchCreateRequest{Items: items}); err == nil || !strings.Contains(err.Error(), "最多新建") {
		t.Fatalf("超大批次应拒绝: %v", err)
	}
}
