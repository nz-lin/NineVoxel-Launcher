package download

import "testing"

func TestLargeTransferProgressRaisesConcurrencyBeforeCompletion(t *testing.T) {
	now := int64(10_000)
	queue := NewQueue(QueueOptions{Now: func() int64 { return now }})
	host := "cdn.example"
	// 模拟全局四个、同主机四个任务都仍在传输，后面还有排队文件。
	for _, id := range []string{"a", "b", "c", "d"} {
		queue.tasks[id] = &Task{ID: id, State: StateDownloading, SourceURI: "https://" + host + "/" + id}
		queue.running[id] = struct{}{}
	}
	// 其余主机的任务填满全局窗口，队列后面还有待调度文件。
	for index := 0; index < defaultGlobalConcurrency-4; index++ {
		queue.running[string(rune('i'+index))] = struct{}{}
	}
	queue.hostRunning[host] = initialPerHostConcurrency
	queue.pending = []string{"e"}

	queue.observeTransferProgress("a", host, 1<<20)
	if queue.adaptiveConcurrency != initialGlobalConcurrency || queue.hostConcurrencyLocked(host) != initialPerHostConcurrency {
		t.Fatal("首次进度只能建立观察基线，不能立即扩窗")
	}
	now += progressRampIntervalMs - 1
	queue.observeTransferProgress("a", host, 2<<20)
	if queue.adaptiveConcurrency != initialGlobalConcurrency || queue.hostConcurrencyLocked(host) != initialPerHostConcurrency {
		t.Fatal("未到提升间隔时不应扩窗")
	}
	now += 1
	queue.observeTransferProgress("a", host, 3<<20)
	if queue.adaptiveConcurrency != initialGlobalConcurrency+1 || queue.hostConcurrencyLocked(host) != initialPerHostConcurrency+1 {
		t.Fatalf("传输大文件期间持续有进展应提升全局与同主机窗口，实际 global=%d host=%d", queue.adaptiveConcurrency, queue.hostConcurrencyLocked(host))
	}

	// 没有新落盘字节时，即使时间过去也不能继续增加。
	now += progressRampIntervalMs * 2
	queue.observeTransferProgress("a", host, 3<<20)
	if queue.adaptiveConcurrency != initialGlobalConcurrency+1 || queue.hostConcurrencyLocked(host) != initialPerHostConcurrency+1 {
		t.Fatal("重复的旧进度不应继续扩窗")
	}

	// 持续进展最终只能到达硬上限。
	for next := int64(4); next < 100; next++ {
		// 同主机的新任务由真实调度在扩窗后填入；全局运行数已足以填满上限。
		queue.hostRunning[host] = queue.hostConcurrencyLocked(host)
		now += progressRampIntervalMs
		queue.observeTransferProgress("a", host, next<<20)
	}
	if queue.adaptiveConcurrency != defaultGlobalConcurrency || queue.hostConcurrencyLocked(host) != defaultPerHostConcurrency {
		t.Fatalf("进度扩窗不得越过硬上限，实际 global=%d host=%d", queue.adaptiveConcurrency, queue.hostConcurrencyLocked(host))
	}
}

func TestProgressWithoutQueuedFilesDoesNotRaiseWindow(t *testing.T) {
	now := int64(20_000)
	queue := NewQueue(QueueOptions{Now: func() int64 { return now }})
	host := "cdn.example"
	queue.tasks["a"] = &Task{ID: "a", State: StateDownloading}
	queue.running["a"] = struct{}{}
	queue.hostRunning[host] = 1
	for next := int64(1); next <= 4; next++ {
		now += progressRampIntervalMs
		queue.observeTransferProgress("a", host, next<<20)
	}
	if queue.adaptiveConcurrency != initialGlobalConcurrency || queue.hostConcurrencyLocked(host) != initialPerHostConcurrency {
		t.Fatal("没有排队任务时不应为了扩窗而增加连接")
	}
}
