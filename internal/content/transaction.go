package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// 内容事务日志：安装 / 删除在替换磁盘文件前先写日志，崩溃后据此提交或回滚，
// 保证「索引记录」与「磁盘文件」不会长期不一致。

const (
	contentTxnFileName      = ".nv-content-transaction.json"
	contentTxnSchemaVersion = 1
)

// txnFile 描述事务中的一个文件（路径相对 .minecraft）。
type txnFile struct {
	Path      string `json:"path"`
	TrashPath string `json:"trashPath,omitempty"`
	TempPath  string `json:"tempPath,omitempty"`
	SHA512    string `json:"sha512,omitempty"`
	SizeBytes int64  `json:"sizeBytes,omitempty"`
}

// contentTransaction 是 .minecraft/.nv-content-transaction.json 的结构。
type contentTransaction struct {
	SchemaVersion int          `json:"schemaVersion"`
	ID            string       `json:"id"`
	Operation     string       `json:"operation"`
	InstanceID    string       `json:"instanceId"`
	Phase         string       `json:"phase"`
	OldFiles      []txnFile    `json:"oldFiles,omitempty"`
	NewFiles      []txnFile    `json:"newFiles,omitempty"`
	TrashFiles    []string     `json:"trashFiles,omitempty"`
	IndexBefore   contentIndex `json:"indexBefore"`
	IndexAfter    contentIndex `json:"indexAfter"`
	CreatedAtMs   int64        `json:"createdAtMs"`
	CompletedAtMs int64        `json:"completedAtMs,omitempty"`
}

func contentTxnPath(gameDir string) string {
	return filepath.Join(gameDir, contentTxnFileName)
}

func writeContentTransaction(gameDir string, txn *contentTransaction) error {
	txn.SchemaVersion = contentTxnSchemaVersion
	raw, err := json.MarshalIndent(txn, "", "  ")
	if err != nil {
		return errors.New("无法编码内容事务日志")
	}
	if err := writeFileAtomic(contentTxnPath(gameDir), append(raw, '\n'), 0o644); err != nil {
		return errors.New("无法写入内容事务日志")
	}
	return nil
}

func readContentTransaction(gameDir string) (*contentTransaction, error) {
	raw, err := os.ReadFile(contentTxnPath(gameDir))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, errors.New("无法读取内容事务日志")
	}
	if len(raw) == 0 || len(raw) > maxIndexBytes {
		return nil, errors.New("内容事务日志大小异常")
	}
	var txn contentTransaction
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if unmarshalErr := decoder.Decode(&txn); unmarshalErr != nil {
		return nil, errors.New("内容事务日志格式损坏")
	}
	if trailingErr := decoder.Decode(&struct{}{}); trailingErr != io.EOF {
		return nil, errors.New("内容事务日志包含多余内容")
	}
	if txn.SchemaVersion != contentTxnSchemaVersion {
		return nil, errors.New("内容事务日志版本不受支持")
	}
	if txn.InstanceID == "" || txn.Operation == "" {
		return nil, errors.New("内容事务日志缺少必要字段")
	}
	return &txn, nil
}

func removeContentTransaction(gameDir string) {
	_ = os.Remove(contentTxnPath(gameDir))
}

func safeTxnRelative(rel string) (string, bool) {
	if rel == "" {
		return "", false
	}
	normalized := filepath.ToSlash(filepath.Clean(filepath.FromSlash(rel)))
	if normalized == "." || normalized == ".." || strings.HasPrefix(normalized, "../") || strings.HasPrefix(normalized, "/") || filepath.IsAbs(rel) {
		return "", false
	}
	return normalized, true
}

func transactionFileAbs(gameDir, rel string) (string, bool) {
	clean, ok := safeTxnRelative(rel)
	if !ok {
		return "", false
	}
	return filepath.Join(gameDir, filepath.FromSlash(clean)), true
}

func indexesEqual(left, right contentIndex) bool {
	normalize := func(idx contentIndex) contentIndex {
		idx.SchemaVersion = contentIndexSchemaVersion
		if idx.Files == nil {
			idx.Files = map[string]indexedFile{}
		}
		return idx
	}
	return reflect.DeepEqual(normalize(left), normalize(right))
}

// cleanupOrphanTempFiles 清理下载临时文件与索引临时文件。
func cleanupOrphanTempFiles(gameDir string) {
	for _, sub := range []string{"mods", "shaderpacks", "resourcepacks"} {
		dir := filepath.Join(gameDir, sub)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			if strings.HasPrefix(entry.Name(), ".nv-download-") {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
	instanceDir := filepath.Dir(gameDir)
	entries, err := os.ReadDir(instanceDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasPrefix(name, "."+contentIndexFileName+".tmp-") {
			_ = os.Remove(filepath.Join(instanceDir, name))
		}
	}
	// 删除过期且无对应事务引用的临时下载文件（超过 24 小时）。
	for _, sub := range []string{"mods", "shaderpacks", "resourcepacks"} {
		dir := filepath.Join(gameDir, sub)
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".nv-download-") {
				continue
			}
			info, statErr := entry.Info()
			if statErr != nil {
				continue
			}
			if time.Since(info.ModTime()) > 24*time.Hour {
				_ = os.Remove(filepath.Join(dir, entry.Name()))
			}
		}
	}
}

// RecoverAllContentTransactions 扫描数据根下全部实例，恢复未完成的内容事务。
func RecoverAllContentTransactions(root string) (int, error) {
	if strings.TrimSpace(root) == "" {
		return 0, nil
	}
	instancesRoot := filepath.Join(root, "instances")
	entries, err := os.ReadDir(instancesRoot)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, errors.New("无法读取实例目录以恢复内容事务")
	}
	recovered := 0
	for _, entry := range entries {
		if !entry.IsDir() || entry.Type()&os.ModeSymlink != 0 || !validateInstanceID(entry.Name()) {
			continue
		}
		gameDir := filepath.Join(instancesRoot, entry.Name(), ".minecraft")
		// 显式传入正在扫描的实例目录名：日志中的 InstanceID 必须与之一致。
		done, recoverErr := recoverContentTransactionFor(gameDir, entry.Name(), true)
		if recoverErr != nil {
			return recovered, recoverErr
		}
		if done {
			recovered++
		} else {
			// 没有事务日志时也清掉孤儿临时文件。
			cleanupOrphanTempFiles(gameDir)
		}
	}
	return recovered, nil
}
