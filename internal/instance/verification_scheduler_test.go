package instance

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/core"
)

func TestBackgroundVerificationIsBoundedAndPrioritizesRetryTarget(t *testing.T) {
	s := testService(t)
	ids := make([]string, 0, 6)
	byRoot := make(map[string]string)
	labelByID := make(map[string]string)
	for _, name := range []string{"普通1", "普通2", "重试目标", "普通3", "普通4", "普通5"} {
		item, coreRoot, _ := setupLargeCoreInstance(t, s, name, 2)
		ids = append(ids, item.ID)
		byRoot[filepath.Clean(coreRoot)] = item.ID
		labelByID[item.ID] = name
	}
	targetID := ids[2]
	s.mu.Lock()
	s.ensureVerificationMapsLocked()
	s.verification.priority[targetID] = true
	s.mu.Unlock()

	originalVerify := verifyCoreWithSnapshot
	entered := make(chan string, len(ids))
	release := make(chan struct{})
	var active, peak atomic.Int32
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		now := active.Add(1)
		for {
			old := peak.Load()
			if now <= old || peak.CompareAndSwap(old, now) {
				break
			}
		}
		id := byRoot[filepath.Clean(root)]
		entered <- id
		select {
		case <-release:
			result, snapshot, err := originalVerify(ctx, root, manifest, level)
			active.Add(-1)
			return result, snapshot, err
		case <-ctx.Done():
			active.Add(-1)
			return core.VerifyReport{}, "", ctx.Err()
		}
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	if _, err := s.ListInstances(); err != nil {
		t.Fatal(err)
	}
	firstTwo := make([]string, 0, 2)
	for range verificationMaxConcurrent {
		select {
		case id := <-entered:
			firstTwo = append(firstTwo, id)
		case <-time.After(3 * time.Second):
			t.Fatal("有界核验 worker 未启动")
		}
	}
	seenTarget := false
	for _, id := range firstTwo {
		if id == targetID {
			seenTarget = true
		}
	}
	if !seenTarget {
		t.Fatalf("刚重试的目标 %s 应优先进入前两个核验，实际 %v / %v / target=%s", targetID, firstTwo, labelByID, labelByID[targetID])
	}
	select {
	case id := <-entered:
		t.Fatalf("核验并发超过上限，第三个任务 %s 已开始", id)
	case <-time.After(80 * time.Millisecond):
	}
	if got := peak.Load(); got > verificationMaxConcurrent {
		t.Fatalf("核验并发峰值 %d，超过上限 %d", got, verificationMaxConcurrent)
	}
	close(release)
	for range len(ids) - verificationMaxConcurrent {
		select {
		case <-entered:
		case <-time.After(3 * time.Second):
			t.Fatal("等待排队核验开始超时")
		}
	}
	s.workers.Wait()
	if got := peak.Load(); got > verificationMaxConcurrent {
		t.Fatalf("完整核验期间并发峰值 %d，超过上限 %d", got, verificationMaxConcurrent)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if entry, ok := s.verification.cache[id]; !ok || entry.Status != coreVerificationOK {
			t.Fatalf("排队核验最终应完成并写入缓存: id=%s entry=%+v ok=%v", id, entry, ok)
		}
	}
}
