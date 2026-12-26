package content

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	txnOperationInstall = "install"
	txnOperationRemove  = "remove"
)

// 内容事务的路径不是任意相对路径：按 operation 只允许落在实例内容目录
// （mods / shaderpacks / resourcepacks）、这些目录下的临时下载文件，以及
// .nv-content-trash 中对应类别的回收站条目。恢复前一次性完成全部校验；
// 任一字段非法或未知都返回错误并保持日志原样，绝不先清理文件再报错。

var txnContentDirs = map[string]struct{}{
	"mods":          {},
	"shaderpacks":   {},
	"resourcepacks": {},
}

func instanceIDFromGameDir(gameDir string) (string, error) {
	cleaned := filepath.Clean(gameDir)
	if filepath.Base(cleaned) != ".minecraft" {
		return "", errors.New("内容事务恢复路径不是实例游戏目录")
	}
	id := filepath.Base(filepath.Dir(cleaned))
	if !validateInstanceID(id) {
		return "", errors.New("内容事务恢复路径的实例标识无效")
	}
	return id, nil
}

func validTransactionToken(token string) bool {
	if token == "" || token == "." || token == ".." || len(token) > 128 {
		return false
	}
	for _, char := range token {
		if char == '/' || char == '\\' || char == ':' || char < 0x20 {
			return false
		}
	}
	return true
}

// strictTxnSegments 只接受规范的斜杠相对路径，拒绝反斜杠、盘符/ADS 冒号、
// 非规范拼写（例如 a/../b、./a、重复斜杠）以及任何越界段。
func strictTxnSegments(rel string) ([]string, error) {
	if rel == "" || strings.ContainsAny(rel, "\\:\x00") || strings.HasPrefix(rel, "/") {
		return nil, errors.New("内容事务路径不是合法的相对路径")
	}
	if path.Clean(rel) != rel {
		return nil, errors.New("内容事务路径不是规范路径")
	}
	segments := strings.Split(rel, "/")
	for _, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, errors.New("内容事务路径包含非法段")
		}
	}
	return segments, nil
}

// ensureNoSymlinkChain 从 gameDir 起逐段 Lstat，拒绝任何已存在的符号链接
// （包括中间目录与最终文件）以及“中间组件不是目录”的情况。
func ensureNoSymlinkChain(gameDir string, segments []string) error {
	info, err := os.Lstat(gameDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errors.New("实例游戏目录不存在")
		}
		return errors.New("无法校验实例游戏目录")
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("实例游戏目录是符号链接，拒绝恢复内容事务")
	}
	if !info.IsDir() {
		return errors.New("实例游戏目录不是目录")
	}
	current := gameDir
	for index, segment := range segments {
		current = filepath.Join(current, segment)
		componentInfo, statErr := os.Lstat(current)
		if errors.Is(statErr, fs.ErrNotExist) {
			// 后面的组件不可能独立存在；到此为止即可。
			return nil
		}
		if statErr != nil {
			return errors.New("无法校验内容事务路径组件")
		}
		if componentInfo.Mode()&os.ModeSymlink != 0 {
			return errors.New("内容事务路径包含符号链接，拒绝恢复")
		}
		if index < len(segments)-1 && !componentInfo.IsDir() {
			return errors.New("内容事务路径的中间组件不是目录")
		}
		if index == len(segments)-1 && !componentInfo.Mode().IsRegular() {
			return errors.New("内容事务目标不是普通文件")
		}
	}
	return nil
}

func validateContentFileSegments(gameDir string, segments []string) error {
	if len(segments) != 2 {
		return errors.New("内容文件路径不在允许的内容目录中")
	}
	if _, ok := txnContentDirs[segments[0]]; !ok {
		return errors.New("内容文件路径不在允许的内容目录中")
	}
	name := segments[1]
	if name == "" || name == ".meta.json" || strings.HasPrefix(name, ".nv-download-") {
		return errors.New("内容文件路径使用了不允许的文件名")
	}
	return ensureNoSymlinkChain(gameDir, segments)
}

func validateTempFileSegments(gameDir string, segments []string, expectedDir string) error {
	if len(segments) != 2 || !strings.HasPrefix(segments[1], ".nv-download-") || len(segments[1]) <= len(".nv-download-") {
		return errors.New("内容事务临时文件路径不在允许的临时目录中")
	}
	if segments[0] != expectedDir {
		return errors.New("内容事务临时文件与目标内容的类别目录不一致")
	}
	return ensureNoSymlinkChain(gameDir, segments)
}

func validateTrashFileSegments(gameDir string, segments []string, expectedDir, txnID string) error {
	if len(segments) != 3 || segments[0] != contentTrashDirName {
		return errors.New("内容事务回收站路径不在内容回收目录中")
	}
	if _, ok := txnContentDirs[segments[1]]; !ok || segments[1] != expectedDir {
		return errors.New("内容事务回收站路径与内容类别目录不一致")
	}
	prefix := txnID + "-"
	if !strings.HasPrefix(segments[2], prefix) || len(segments[2]) <= len(prefix) {
		return errors.New("内容事务回收站条目与事务标识不匹配")
	}
	return ensureNoSymlinkChain(gameDir, segments)
}

// validateContentTransaction 校验事务与正在恢复的实例、操作类型、阶段和
// 每个路径的角色；只读，不修改磁盘。
func validateContentTransaction(gameDir string, txn *contentTransaction, expectedInstanceID string) error {
	if txn == nil {
		return errors.New("内容事务日志为空")
	}
	if !validateInstanceID(expectedInstanceID) {
		return errors.New("正在恢复的实例标识无效")
	}
	derivedID, err := instanceIDFromGameDir(gameDir)
	if err != nil {
		return err
	}
	if derivedID != expectedInstanceID || txn.InstanceID != expectedInstanceID {
		return errors.New("内容事务日志的实例标识与正在恢复的实例不一致")
	}
	if !validTransactionToken(txn.ID) {
		return errors.New("内容事务标识无效")
	}
	if len(txn.TrashFiles) != 0 {
		return errors.New("内容事务日志包含未识别的回收站字段")
	}
	switch txn.Operation {
	case txnOperationInstall:
		switch txn.Phase {
		case "prepared", "moved-old", "written":
		default:
			return fmt.Errorf("未知的内容事务阶段：%s", txn.Phase)
		}
		if len(txn.NewFiles) == 0 {
			return errors.New("安装事务缺少新文件记录")
		}
	case txnOperationRemove:
		switch txn.Phase {
		case "prepared", "moved-old":
		default:
			return fmt.Errorf("未知的删除事务阶段：%s", txn.Phase)
		}
		if len(txn.NewFiles) != 0 {
			return errors.New("删除事务不得包含新文件记录")
		}
		if len(txn.OldFiles) != 1 {
			return errors.New("删除事务必须且只能包含一个旧文件记录")
		}
	default:
		return fmt.Errorf("未知的内容事务操作：%s", txn.Operation)
	}

	seenOldPaths := map[string]struct{}{}
	seenNewPaths := map[string]struct{}{}
	seenTrash := map[string]struct{}{}

	validateOld := func(file txnFile) error {
		segments, segErr := strictTxnSegments(file.Path)
		if segErr != nil {
			return segErr
		}
		if err := validateContentFileSegments(gameDir, segments); err != nil {
			return err
		}
		if _, duplicate := seenOldPaths[file.Path]; duplicate {
			return errors.New("内容事务包含重复的旧文件路径")
		}
		seenOldPaths[file.Path] = struct{}{}
		if file.TrashPath == "" {
			return errors.New("内容事务旧文件缺少回收站路径")
		}
		trashSegments, trashErr := strictTxnSegments(file.TrashPath)
		if trashErr != nil {
			return trashErr
		}
		if err := validateTrashFileSegments(gameDir, trashSegments, segments[0], txn.ID); err != nil {
			return err
		}
		if _, duplicate := seenTrash[file.TrashPath]; duplicate {
			return errors.New("内容事务包含重复的回收站路径")
		}
		seenTrash[file.TrashPath] = struct{}{}
		if file.TempPath != "" {
			tempSegments, tempErr := strictTxnSegments(file.TempPath)
			if tempErr != nil {
				return tempErr
			}
			if err := validateTempFileSegments(gameDir, tempSegments, segments[0]); err != nil {
				return err
			}
		}
		return nil
	}

	for _, file := range txn.OldFiles {
		if err := validateOld(file); err != nil {
			return err
		}
	}
	for _, file := range txn.NewFiles {
		segments, segErr := strictTxnSegments(file.Path)
		if segErr != nil {
			return segErr
		}
		if err := validateContentFileSegments(gameDir, segments); err != nil {
			return err
		}
		if _, duplicate := seenNewPaths[file.Path]; duplicate {
			return errors.New("内容事务包含重复的新文件路径")
		}
		seenNewPaths[file.Path] = struct{}{}
		if file.TrashPath != "" {
			return errors.New("内容事务新文件不得携带回收站路径")
		}
		if file.TempPath == "" {
			return errors.New("安装事务新文件缺少临时文件路径")
		}
		tempSegments, tempErr := strictTxnSegments(file.TempPath)
		if tempErr != nil {
			return tempErr
		}
		if err := validateTempFileSegments(gameDir, tempSegments, segments[0]); err != nil {
			return err
		}
	}
	return nil
}

// RecoverContentTransaction 在实例内容被再次修改前恢复未完成的内容事务。
//
// 恢复的实例身份由 gameDir 的 instances/<id>/.minecraft 布局确定；日志中的
// InstanceID 必须与它一致。非法/未知日志只返回错误并保留原文件与日志。
func RecoverContentTransaction(gameDir string) (bool, error) {
	expectedID, err := instanceIDFromGameDir(gameDir)
	if err != nil {
		return false, err
	}
	return recoverContentTransactionFor(gameDir, expectedID, true)
}

// rollbackContentTransaction 强制回滚当前事务（取消失败等显式放弃路径），
// 即使全部新文件已写入且日志处于 written 阶段也不向前提交。
func rollbackContentTransaction(gameDir, instanceID string) (bool, error) {
	return recoverContentTransactionFor(gameDir, instanceID, false)
}

func allTxnNewFilesPresent(gameDir string, files []txnFile) bool {
	if len(files) == 0 {
		return false
	}
	for _, file := range files {
		abs, ok := transactionFileAbs(gameDir, file.Path)
		if !ok {
			return false
		}
		info, err := os.Lstat(abs)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
	}
	return true
}

func removeTxnFileIfExists(abs string) error {
	if err := os.Remove(abs); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func recoverContentTransactionFor(gameDir, expectedInstanceID string, allowForwardCommit bool) (bool, error) {
	gameDir = filepath.Clean(gameDir)
	txn, err := readContentTransaction(gameDir)
	if err != nil || txn == nil {
		return false, err
	}
	// 先完整校验：非法日志必须在任何删除、写入、清理动作之前被拒绝，日志保留。
	if validateErr := validateContentTransaction(gameDir, txn, expectedInstanceID); validateErr != nil {
		return false, validateErr
	}
	indexPath := filepath.Join(filepath.Dir(gameDir), contentIndexFileName)
	current, indexErr := readContentIndex(indexPath)
	if indexErr != nil {
		// 索引损坏时保留事务日志与所有内容文件，交由上层报错排查。
		return false, indexErr
	}

	committed := indexesEqual(current, txn.IndexAfter)
	if !committed && allowForwardCommit && txn.Operation == txnOperationInstall && txn.Phase == "written" {
		// 仅安装替换在“全部新文件已落盘、索引未写”的窗口允许继续提交。
		// 删除事务绝不凭 Phase 或文件存在性向前提交。
		if allTxnNewFilesPresent(gameDir, txn.NewFiles) {
			if writeErr := writeContentIndex(indexPath, txn.IndexAfter); writeErr != nil {
				return false, writeErr
			}
			committed = true
		}
	}

	if committed {
		// 向前完成：
		//   - 安装替换：新文件生效，旧版本保留在回收站供用户恢复（与正常完成一致）；
		//   - 用户删除：索引已提交，文件必须留在回收站，不得被恢复逻辑永久删除。
		// 两者都只清理事务临时文件（TempPath 已被校验为 .nv-download-*）与日志。
		for _, file := range txn.NewFiles {
			if file.TempPath == "" {
				continue
			}
			abs, ok := transactionFileAbs(gameDir, file.TempPath)
			if !ok {
				return false, errors.New("内容事务临时文件路径无效")
			}
			if removeErr := removeTxnFileIfExists(abs); removeErr != nil {
				return false, errors.New("无法清理内容事务临时文件；事务日志已保留")
			}
		}
		cleanupOrphanTempFiles(gameDir)
		if removeErr := removeTxnFileIfExists(contentTxnPath(gameDir)); removeErr != nil {
			return false, errors.New("无法移除已完成的内容事务日志")
		}
		return true, nil
	}

	// 回滚：移除事务写入的新文件，恢复旧文件到原路径与 IndexBefore。
	for _, file := range txn.NewFiles {
		abs, ok := transactionFileAbs(gameDir, file.Path)
		if !ok {
			return false, errors.New("内容事务新文件路径无效")
		}
		// 新文件路径可能与旧文件路径相同（同名替换）：先移除新文件才能把旧文件复位。
		if removeErr := removeTxnFileIfExists(abs); removeErr != nil {
			return false, errors.New("无法回滚内容事务：移除新文件失败；事务日志已保留")
		}
		if file.TempPath != "" {
			tempAbs, tempOK := transactionFileAbs(gameDir, file.TempPath)
			if !tempOK {
				return false, errors.New("内容事务临时文件路径无效")
			}
			if removeErr := removeTxnFileIfExists(tempAbs); removeErr != nil {
				return false, errors.New("无法回滚内容事务：清理临时文件失败；事务日志已保留")
			}
		}
	}
	for _, file := range txn.OldFiles {
		trashAbs, trashOK := transactionFileAbs(gameDir, file.TrashPath)
		targetAbs, targetOK := transactionFileAbs(gameDir, file.Path)
		if !trashOK || !targetOK {
			return false, errors.New("内容事务旧文件路径无效")
		}
		if _, statErr := os.Lstat(trashAbs); statErr == nil {
			if mkErr := os.MkdirAll(filepath.Dir(targetAbs), 0o755); mkErr != nil {
				return false, errors.New("无法回滚内容事务：创建目标目录失败；事务日志已保留")
			}
			if renameErr := os.Rename(trashAbs, targetAbs); renameErr != nil {
				return false, errors.New("无法回滚内容事务：从回收站恢复旧文件失败；事务日志已保留")
			}
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			return false, errors.New("无法读取回收站旧文件；事务日志已保留")
		} else if info, targetErr := os.Lstat(targetAbs); targetErr != nil || !info.Mode().IsRegular() {
			// 回收站里没有旧文件时，旧文件必须仍在原位（事务尚未移动它），否则无法安全回滚。
			return false, errors.New("无法回滚内容事务：旧文件既不在回收站也不在原位置；事务日志已保留")
		}
	}
	if writeErr := writeContentIndex(indexPath, txn.IndexBefore); writeErr != nil {
		return false, writeErr
	}
	cleanupOrphanTempFiles(gameDir)
	if removeErr := removeTxnFileIfExists(contentTxnPath(gameDir)); removeErr != nil {
		return false, errors.New("无法移除已回滚的内容事务日志")
	}
	return true, nil
}
