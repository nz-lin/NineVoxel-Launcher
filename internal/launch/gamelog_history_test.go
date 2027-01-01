package launch

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/events"
)

// setTestGameLogChannel 把给定通道安装为当前活动通道，并在测试结束时清理。
func setTestGameLogChannel(t *testing.T, channel *gameLogChannel) {
	t.Helper()
	testSvc.gameLogManager.mu.Lock()
	testSvc.gameLogManager.current = channel
	testSvc.gameLogManager.last = nil
	testSvc.gameLogManager.mu.Unlock()
	t.Cleanup(func() {
		testSvc.gameLogManager.mu.Lock()
		testSvc.gameLogManager.current = nil
		testSvc.gameLogManager.last = nil
		testSvc.gameLogManager.mu.Unlock()
	})
}

// useTempGameLogDir 把历史日志目录指向临时目录，并在测试结束时恢复。
func useTempGameLogDir(t *testing.T, dir string) {
	t.Helper()
	previous := testSvc.gameLogDir
	testSvc.gameLogDir = func() string { return dir }
	t.Cleanup(func() { testSvc.gameLogDir = previous })
}

// TestQueryGameLogSeqCursorKeepsSameMillisecondLines 验证同一毫秒内的多行跨页时不丢行。
func TestQueryGameLogSeqCursorKeepsSameMillisecondLines(t *testing.T) {
	const sameMs int64 = 1_700_000_000_000
	channel := &gameLogChannel{launchID: "paging-same-ms"}
	for index := 1; index <= 5; index++ {
		channel.lines = append(channel.lines, events.GameLogLine{
			Sequence:    int64(index),
			TimestampMs: sameMs,
			Stream:      streamStdout,
			Text:        "line",
		})
	}
	setTestGameLogChannel(t, channel)

	seen := map[int64]bool{}
	beforeSeq := int64(0)
	pages := 0
	for {
		snapshot, queryErr := testSvc.queryGameLog("paging-same-ms", 0, beforeSeq, 2)
		if queryErr != nil {
			t.Fatalf("查询失败: %v", queryErr)
		}
		if snapshot.totalLines != 5 {
			t.Fatalf("总行数期望 5，实际 %d", snapshot.totalLines)
		}
		pages++
		for _, line := range snapshot.lines {
			if seen[line.Sequence] {
				t.Fatalf("序号 %d 被重复返回", line.Sequence)
			}
			seen[line.Sequence] = true
		}
		if !snapshot.hasMore {
			break
		}
		if snapshot.nextBeforeSeq != snapshot.lines[len(snapshot.lines)-1].Sequence {
			t.Fatalf("游标应取本页最旧行的序号")
		}
		beforeSeq = snapshot.nextBeforeSeq
		if pages > 5 {
			t.Fatal("分页未收敛")
		}
	}
	if len(seen) != 5 {
		t.Fatalf("应返回全部 5 行，实际 %d 行", len(seen))
	}
	if pages != 3 {
		t.Fatalf("期望 3 页（2+2+1），实际 %d 页", pages)
	}
}

// TestQueryGameLogExactPageHasNoMore 验证恰好满页时 hasMore 为 false，不会多出空翻页。
func TestQueryGameLogExactPageHasNoMore(t *testing.T) {
	channel := &gameLogChannel{launchID: "paging-exact"}
	for index := 1; index <= 4; index++ {
		channel.lines = append(channel.lines, events.GameLogLine{
			Sequence:    int64(index),
			TimestampMs: int64(1000 + index),
			Stream:      streamStdout,
			Text:        "line",
		})
	}
	setTestGameLogChannel(t, channel)

	first, queryErr := testSvc.queryGameLog("paging-exact", 0, 0, 2)
	if queryErr != nil {
		t.Fatalf("第一页查询失败: %v", queryErr)
	}
	if !first.hasMore {
		t.Fatal("第一页之后还有更早的行，hasMore 应为 true")
	}
	second, queryErr := testSvc.queryGameLog("paging-exact", 0, first.nextBeforeSeq, 2)
	if queryErr != nil {
		t.Fatalf("第二页查询失败: %v", queryErr)
	}
	if len(second.lines) != 2 {
		t.Fatalf("第二页期望 2 行，实际 %d", len(second.lines))
	}
	if second.hasMore {
		t.Fatal("恰好取满最后一页时 hasMore 应为 false")
	}
}

// TestQueryGameLogLegacyBeforeMsCursor 验证旧的时间游标仍然按「早于该时间」过滤。
func TestQueryGameLogLegacyBeforeMsCursor(t *testing.T) {
	channel := &gameLogChannel{launchID: "paging-legacy"}
	channel.lines = append(channel.lines,
		events.GameLogLine{Sequence: 1, TimestampMs: 1000, Stream: streamStdout, Text: "a"},
		events.GameLogLine{Sequence: 2, TimestampMs: 2000, Stream: streamStdout, Text: "b"},
		events.GameLogLine{Sequence: 3, TimestampMs: 2000, Stream: streamStdout, Text: "c"},
	)
	setTestGameLogChannel(t, channel)

	snapshot, queryErr := testSvc.queryGameLog("paging-legacy", 2000, 0, 0)
	if queryErr != nil {
		t.Fatalf("查询失败: %v", queryErr)
	}
	if len(snapshot.lines) != 1 || snapshot.lines[0].Sequence != 1 {
		t.Fatalf("时间游标应只返回早于 2000ms 的行，实际 %#v", snapshot.lines)
	}
}

// TestParseStoredGameLogLines 验证落盘行格式解析。
func TestParseStoredGameLogLines(t *testing.T) {
	content := "2026-12-31 21:19:03.123 [stdout] hello world\n" +
		"2026-12-31 21:19:03.124 [stderr] boom\n" +
		"not a stamped line\n"

	lines := parseStoredGameLogLines(content)
	if len(lines) != 3 {
		t.Fatalf("期望解析 3 行，实际 %d", len(lines))
	}
	if lines[0].Sequence != 1 || lines[0].Stream != streamStdout || lines[0].Text != "hello world" {
		t.Fatalf("第 1 行解析不符: %#v", lines[0])
	}
	if lines[0].TimestampMs == 0 {
		t.Fatal("第 1 行应解析出时间戳")
	}
	if lines[1].Sequence != 2 || lines[1].Stream != streamStderr || lines[1].Text != "boom" {
		t.Fatalf("第 2 行解析不符: %#v", lines[1])
	}
	if lines[2].Sequence != 3 || lines[2].Text != "not a stamped line" || lines[2].TimestampMs != 0 {
		t.Fatalf("格式不符的行应保留原文且时间戳为 0: %#v", lines[2])
	}
}

// TestListGameLogHistoryOrder 验证历史列表只含游戏日志且按修改时间倒序。
func TestListGameLogHistoryOrder(t *testing.T) {
	dir := t.TempDir()
	useTempGameLogDir(t, dir)

	older := filepath.Join(dir, "game-aaaa1111-20261230.log")
	newer := filepath.Join(dir, "game-bbbb2222-20261231.log")
	appLog := filepath.Join(dir, "app-20261231.log")
	for _, path := range []string{older, newer, appLog} {
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatalf("写入文件失败: %v", err)
		}
	}
	base := time.Now().Add(-time.Hour)
	_ = os.Chtimes(older, base, base)
	_ = os.Chtimes(newer, base.Add(30*time.Minute), base.Add(30*time.Minute))

	files, err := testSvc.listGameLogHistory()
	if err != nil {
		t.Fatalf("列举历史日志失败: %v", err)
	}
	if len(files) != 2 {
		t.Fatalf("应只列出 2 个游戏日志，实际 %d", len(files))
	}
	if files[0].Name() != filepath.Base(newer) || files[1].Name() != filepath.Base(older) {
		t.Fatalf("应按修改时间倒序，实际 %q, %q", files[0].Name(), files[1].Name())
	}
}

// TestListGameLogHistoryMissingDir 验证日志目录尚未创建时返回空列表而不是错误。
func TestListGameLogHistoryMissingDir(t *testing.T) {
	useTempGameLogDir(t, filepath.Join(t.TempDir(), "not-created-yet"))

	files, err := testSvc.listGameLogHistory()
	if err != nil {
		t.Fatalf("目录不存在时不应报错: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("应返回空列表，实际 %d 个", len(files))
	}
}

// TestReadGameLogHistoryPageAndValidation 验证历史日志分页与文件名白名单。
func TestReadGameLogHistoryPageAndValidation(t *testing.T) {
	dir := t.TempDir()
	useTempGameLogDir(t, dir)

	name := "game-cccc3333-20261231.log"
	content := "2026-12-31 10:00:00.000 [stdout] one\n" +
		"2026-12-31 10:00:00.001 [stdout] two\n" +
		"2026-12-31 10:00:00.002 [stderr] three\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("写入文件失败: %v", err)
	}

	page, readErr := testSvc.readGameLogHistoryPage(name, 0, 2)
	if readErr != nil {
		t.Fatalf("读取历史日志失败: %v", readErr)
	}
	if page.totalLines != 3 || len(page.lines) != 2 || !page.hasMore {
		t.Fatalf("首屏结果不符: total=%d len=%d hasMore=%v", page.totalLines, len(page.lines), page.hasMore)
	}
	if page.lines[0].Sequence != 3 || page.lines[0].Text != "three" || page.lines[0].Stream != streamStderr {
		t.Fatalf("最新行应排在最前: %#v", page.lines[0])
	}

	older, readErr := testSvc.readGameLogHistoryPage(name, page.nextBeforeSeq, 2)
	if readErr != nil {
		t.Fatalf("翻页失败: %v", readErr)
	}
	if len(older.lines) != 1 || older.lines[0].Sequence != 1 || older.hasMore {
		t.Fatalf("第二页结果不符: %#v hasMore=%v", older.lines, older.hasMore)
	}

	invalidNames := []string{"", "../secret.log", "sub/game-aaaa1111-20261231.log", "app-20261231.log", "other.txt"}
	for _, invalid := range invalidNames {
		if _, err := testSvc.readGameLogHistoryPage(invalid, 0, 0); err == nil || err.Code != ErrorCodeLaunchLog {
			t.Fatalf("非法文件名 %q 应被拒绝并返回 %s", invalid, ErrorCodeLaunchLog)
		}
	}

	if _, err := testSvc.readGameLogHistoryPage("game-dddd4444-20261231.log", 0, 0); err == nil || err.Message != messageGameLogHistoryMissing {
		t.Fatalf("不存在的文件应返回缺失文案，实际 %#v", err)
	}
}
