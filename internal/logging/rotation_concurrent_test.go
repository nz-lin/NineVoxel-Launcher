package logging

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentWritersContinueIntoRotatedFiles(t *testing.T) {
	w := newRotationTestWriter(t, 768, 1<<20)
	const writers, perWriter = 12, 20
	expected := make(map[string]bool, writers*perWriter)
	var wait sync.WaitGroup
	for worker := 0; worker < writers; worker++ {
		wait.Add(1)
		go func(worker int) {
			defer wait.Done()
			for index := 0; index < perWriter; index++ {
				message := fmt.Sprintf("rotation-%02d-%02d", worker, index)
				w.write(testRecord(message))
			}
		}(worker)
	}
	wait.Wait()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := listLogFiles(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 2 {
		t.Fatalf("小文件上限下应产生多个轮转文件，实际 %d", len(files))
	}
	for _, file := range files {
		if file.Size() == 0 {
			t.Fatalf("轮转后的文件不应为 0 字节: %s", file.Name())
		}
		raw, readErr := os.ReadFile(filepath.Join(w.dir, file.Name()))
		if readErr != nil {
			t.Fatal(readErr)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var record Record
			if parseErr := json.Unmarshal([]byte(line), &record); parseErr != nil {
				t.Fatalf("轮转文件包含损坏记录 %s: %v", file.Name(), parseErr)
			}
			if record.Component != "rotation-test" || !strings.HasPrefix(record.Message, "rotation-") {
				t.Fatalf("记录串到了错误文件: %+v", record)
			}
			if expected[record.Message] {
				t.Fatalf("重复记录: %s", record.Message)
			}
			expected[record.Message] = true
		}
	}
	if len(expected) != writers*perWriter {
		t.Fatalf("轮转期间丢失记录: got=%d want=%d", len(expected), writers*perWriter)
	}
}
