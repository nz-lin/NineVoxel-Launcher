package content

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// recoveryFixture 构造一个带基础内容索引的实例，供事务日志校验/恢复测试使用。
func recoveryFixture(t *testing.T) (instanceFixture, contentIndex, indexedFile) {
	t.Helper()
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	oldBytes := []byte("original-mod")
	record := indexedFile{
		Kind: KindMod, FileName: "a.jar", ProjectID: "P", VersionID: "V1",
		SHA512: sha512Hex(oldBytes), SizeBytes: int64(len(oldBytes)), Origin: OriginLauncher,
	}
	indexBefore := newContentIndex()
	indexBefore.Files[indexKey(KindMod, "a.jar")] = record
	return fx, indexBefore, record
}

func emptyIndex() contentIndex { return newContentIndex() }

func writeRemoveTransaction(fx instanceFixture, txn *contentTransaction) error {
	return writeContentTransaction(fx.gameDir, txn)
}

// TestRecoveryRejectsInvalidTransactionLogsWithoutMutation 验证恢复日志的
// operation/kind 路径白名单、规范路径、InstanceID 与未知字段校验：非法日志
// 必须原样保留并返回错误，不能删除/移动任何文件（包括孤儿临时文件）。
func TestRecoveryRejectsInvalidTransactionLogsWithoutMutation(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(txn *contentTransaction)
	}{
		{"路径在配置目录", func(txn *contentTransaction) {
			txn.OldFiles[0].Path = "config/secret.txt"
			txn.OldFiles[0].TrashPath = ".nv-content-trash/mods/1700-a.jar"
		}},
		{"路径含父目录回退", func(txn *contentTransaction) {
			txn.OldFiles[0].Path = "mods/../mods/a.jar"
		}},
		{"内容路径嵌套子目录", func(txn *contentTransaction) {
			txn.OldFiles[0].Path = "mods/sub/a.jar"
			txn.OldFiles[0].TrashPath = ".nv-content-trash/mods/1700-a.jar"
		}},
		{"内容路径伪装成下载临时文件", func(txn *contentTransaction) {
			txn.OldFiles[0].Path = "mods/.nv-download-a"
			txn.OldFiles[0].TrashPath = ".nv-content-trash/mods/1700-a.jar"
		}},
		{"旧文件的临时路径越界", func(txn *contentTransaction) {
			txn.OldFiles[0].TempPath = "config/.nv-download-x"
		}},
		{"旧文件临时路径类别不一致", func(txn *contentTransaction) {
			txn.OldFiles[0].TempPath = "shaderpacks/.nv-download-x"
		}},
		{"回收站路径非内容回收目录", func(txn *contentTransaction) {
			txn.OldFiles[0].TrashPath = "config/1700-a.jar"
		}},
		{"回收站路径类别目录不一致", func(txn *contentTransaction) {
			txn.OldFiles[0].TrashPath = ".nv-content-trash/shaderpacks/1700-a.jar"
		}},
		{"回收站路径类别未知", func(txn *contentTransaction) {
			txn.OldFiles[0].TrashPath = ".nv-content-trash/config/1700-a.jar"
		}},
		{"回收站条目不属于当前事务", func(txn *contentTransaction) {
			txn.OldFiles[0].TrashPath = ".nv-content-trash/mods/9999-a.jar"
		}},
		{"未知操作", func(txn *contentTransaction) { txn.Operation = "delete" }},
		{"未知阶段", func(txn *contentTransaction) { txn.Phase = "mystery" }},
		{"事务实例标识不匹配", func(txn *contentTransaction) {
			txn.InstanceID = "inst-ffffffffffffffffffffffffffffffff"
		}},
		{"删除事务包含新文件", func(txn *contentTransaction) {
			txn.NewFiles = []txnFile{{Path: "mods/b.jar", TempPath: "mods/.nv-download-b"}}
		}},
		{"删除事务包含两个旧文件", func(txn *contentTransaction) {
			txn.OldFiles = append(txn.OldFiles, txnFile{Path: "mods/b.jar", TrashPath: ".nv-content-trash/mods/1700-b.jar"})
		}},
		{"反斜杠路径", func(txn *contentTransaction) {
			txn.OldFiles[0].Path = `mods\a.jar`
		}},
		{"带盘符的路径", func(txn *contentTransaction) {
			txn.OldFiles[0].TrashPath = `C:.nv-content-trash/mods/1700-a.jar`
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx, before, _ := recoveryFixture(t)
			trashRel := filepath.Join(contentTrashDirName, "mods", "1700-a.jar")
			writeFile(t, filepath.Join(fx.gameDir, "mods", "a.jar"), []byte("original-mod"))
			writeFile(t, filepath.Join(fx.gameDir, trashRel), []byte("original-mod"))
			// 这些哨兵若被错误地当作文档中的路径处理，会被删除或移动。
			sentinel := []byte("do-not-touch")
			writeFile(t, filepath.Join(fx.gameDir, "config", "secret.txt"), sentinel)
			writeFile(t, filepath.Join(fx.gameDir, "config", ".nv-download-x"), sentinel)
			writeFile(t, filepath.Join(fx.gameDir, "mods", ".nv-download-orphan"), sentinel)
			if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), before); err != nil {
				t.Fatal(err)
			}
			valid := &contentTransaction{
				SchemaVersion: contentTxnSchemaVersion, ID: "1700", Operation: txnOperationRemove,
				InstanceID: testInstanceID, Phase: "moved-old",
				OldFiles: []txnFile{{
					Path: "mods/a.jar", TrashPath: ".nv-content-trash/mods/1700-a.jar",
				}},
				IndexBefore: before, IndexAfter: emptyIndex(), CreatedAtMs: 1,
			}
			if tc.mutate != nil {
				tc.mutate(valid)
			}
			if err := writeRemoveTransaction(fx, valid); err != nil {
				t.Fatal(err)
			}
			logPath := contentTxnPath(fx.gameDir)
			logBefore, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}

			recovered, recoverErr := RecoverContentTransaction(fx.gameDir)
			if recoverErr == nil || recovered {
				t.Fatalf("非法日志应报错且不改动任何文件: recovered=%v err=%v", recovered, recoverErr)
			}
			// 日志必须原样保留。
			logAfter, readErr := os.ReadFile(logPath)
			if readErr != nil || !bytes.Equal(logBefore, logAfter) {
				t.Fatalf("非法日志被改写或删除: err=%v before=%s after=%s", readErr, logBefore, logAfter)
			}
			// 哨兵、被替换的合法原文件/回收站文件都不得被删除。
			for rel, want := range map[string][]byte{
				"config/secret.txt":                 sentinel,
				"config/.nv-download-x":             sentinel,
				"mods/.nv-download-orphan":          sentinel,
				"mods/a.jar":                        []byte("original-mod"),
				".nv-content-trash/mods/1700-a.jar": []byte("original-mod"),
			} {
				got, readFileErr := os.ReadFile(filepath.Join(fx.gameDir, filepath.FromSlash(rel)))
				if readFileErr != nil || !bytes.Equal(got, want) {
					t.Fatalf("非法日志不应触碰 %s: content=%q err=%v", rel, got, readFileErr)
				}
			}
			// 索引必须保持原样。
			indexOnDisk, idxErr := readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
			if idxErr != nil || !indexesEqual(indexOnDisk, before) {
				t.Fatalf("非法日志不应改写索引: %v %+v", idxErr, indexOnDisk)
			}
		})
	}
}

// TestRecoveryRejectsUnknownJSONFieldsAndMissingTempPath 验证未知字段日志与缺少
// 必需临时路径的安装日志都只报错并保留日志。
func TestRecoveryRejectsUnknownJSONFieldsAndMissingTempPath(t *testing.T) {
	t.Run("未知JSON字段", func(t *testing.T) {
		fx, before, _ := recoveryFixture(t)
		writeFile(t, filepath.Join(fx.gameDir, "config", "secret.txt"), []byte("sentinel"))
		valid := &contentTransaction{
			SchemaVersion: contentTxnSchemaVersion, ID: "1700", Operation: txnOperationRemove,
			InstanceID: testInstanceID, Phase: "moved-old",
			OldFiles:    []txnFile{{Path: "config/secret.txt", TrashPath: ".nv-content-trash/mods/1700-secret.txt"}},
			IndexBefore: before, IndexAfter: emptyIndex(), CreatedAtMs: 1,
		}
		if err := writeRemoveTransaction(fx, valid); err != nil {
			t.Fatal(err)
		}
		logPath := contentTxnPath(fx.gameDir)
		raw, _ := os.ReadFile(logPath)
		raw = bytes.Replace(raw, []byte(`"phase": "moved-old"`), []byte(`"phase": "moved-old", "unknownField": true`), 1)
		if err := os.WriteFile(logPath, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if recovered, err := RecoverContentTransaction(fx.gameDir); err == nil || recovered {
			t.Fatalf("未知 JSON 字段应被拒绝: recovered=%v err=%v", recovered, err)
		}
		if _, err := os.Stat(logPath); err != nil {
			t.Fatalf("未知字段日志应保留: %v", err)
		}
		if body, err := os.ReadFile(filepath.Join(fx.gameDir, "config", "secret.txt")); err != nil || string(body) != "sentinel" {
			t.Fatalf("未知字段日志不得触碰其路径: %q %v", body, err)
		}
	})
	t.Run("安装事务缺少临时路径", func(t *testing.T) {
		fx := newInstanceFixture(t, "1.21.1", "fabric")
		writeFile(t, filepath.Join(fx.gameDir, "mods", "new.jar"), []byte("new"))
		txn := &contentTransaction{
			SchemaVersion: contentTxnSchemaVersion, ID: "1701", Operation: txnOperationInstall,
			InstanceID: testInstanceID, Phase: "written",
			NewFiles:    []txnFile{{Path: "mods/new.jar"}},
			IndexBefore: emptyIndex(), IndexAfter: emptyIndex(), CreatedAtMs: 1,
		}
		if err := writeContentTransaction(fx.gameDir, txn); err != nil {
			t.Fatal(err)
		}
		if recovered, err := RecoverContentTransaction(fx.gameDir); err == nil || recovered {
			t.Fatalf("缺少 TempPath 的安装日志应被拒绝: recovered=%v err=%v", recovered, err)
		}
		if body, err := os.ReadFile(filepath.Join(fx.gameDir, "mods", "new.jar")); err != nil || string(body) != "new" {
			t.Fatalf("非法安装日志不得删除文件: %q %v", body, err)
		}
		if _, err := os.Stat(contentTxnPath(fx.gameDir)); err != nil {
			t.Fatalf("非法安装日志应保留: %v", err)
		}
	})
}

// TestRecoveryRejectsSymlinkedContentDirectory 验证路径中间组件为符号链接时
// 恢复必须拒绝，且不触碰链接目标内容。若当前账户无法创建符号链接则跳过。
func TestRecoveryRejectsSymlinkedContentDirectory(t *testing.T) {
	fx, before, _ := recoveryFixture(t)
	external := t.TempDir()
	writeFile(t, filepath.Join(external, "a.jar"), []byte("outside-original"))
	link := filepath.Join(fx.gameDir, "shaderpacks")
	if err := os.Symlink(external, link); err != nil {
		// Windows 非管理员账户通常无权创建符号链接，但可以创建目录联接
		// （junction，同样是重解析点，用于验证中间目录链接被拒绝）。
		created := false
		if runtime.GOOS == "windows" {
			if output, cmdErr := exec.Command("cmd", "/c", "mklink", "/J", link, external).CombinedOutput(); cmdErr == nil {
				created = true
			} else {
				t.Logf("mklink /J 失败: %v %s", cmdErr, output)
			}
		}
		if !created {
			t.Skipf("当前环境无法创建符号链接/目录联接，无法运行此平台相关测试: %v", err)
		}
	}
	txn := &contentTransaction{
		SchemaVersion: contentTxnSchemaVersion, ID: "1702", Operation: txnOperationRemove,
		InstanceID: testInstanceID, Phase: "moved-old",
		OldFiles:    []txnFile{{Path: "shaderpacks/a.jar", TrashPath: ".nv-content-trash/shaderpacks/1702-a.jar"}},
		IndexBefore: before, IndexAfter: emptyIndex(), CreatedAtMs: 1,
	}
	if err := writeContentTransaction(fx.gameDir, txn); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverContentTransaction(fx.gameDir)
	// POSIX 上 Lstat 直接识别为符号链接；Windows 普通账户下创建的目录联接
	// （junction）不会被 os.Lstat 标记为 ModeSymlink，但它是重解析点且不是
	// 普通目录，同样必须被拒绝。
	rejected := err != nil && (strings.Contains(err.Error(), "符号链接") ||
		strings.Contains(err.Error(), "中间组件不是目录") || strings.Contains(err.Error(), "不是普通文件"))
	if recovered || !rejected {
		t.Fatalf("符号链接/目录联接中间目录应被拒绝: recovered=%v err=%v", recovered, err)
	}
	if body, readErr := os.ReadFile(filepath.Join(external, "a.jar")); readErr != nil || string(body) != "outside-original" {
		t.Fatalf("不得触碰链接目标文件: %q %v", body, readErr)
	}
	if _, statErr := os.Stat(contentTxnPath(fx.gameDir)); statErr != nil {
		t.Fatalf("拒绝非法日志时应保留日志: %v", statErr)
	}
}

// TestRecoveryRemoveCommittedCrashWindowKeepsFileInTrash 覆盖“文件已移入内容
// 回收站、IndexAfter 已提交、事务日志还没删除”的崩溃窗口：启动恢复必须只删
// 日志（及孤儿临时文件），已成功删除的内容留在回收站，不能被永久删除。
func TestRecoveryRemoveCommittedCrashWindowKeepsFileInTrash(t *testing.T) {
	fx, before, _ := recoveryFixture(t)
	trashRel := ".nv-content-trash/mods/1700-a.jar"
	writeFile(t, filepath.Join(fx.gameDir, filepath.FromSlash(trashRel)), []byte("deleted-content-bytes"))
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", "a.jar")); !os.IsNotExist(err) {
		t.Fatalf("前置条件：原位置文件应已移走: %v", err)
	}
	if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), emptyIndex()); err != nil {
		t.Fatal(err)
	}
	txn := &contentTransaction{
		SchemaVersion: contentTxnSchemaVersion, ID: "1700", Operation: txnOperationRemove,
		InstanceID: testInstanceID, Phase: "moved-old",
		OldFiles:    []txnFile{{Path: "mods/a.jar", TrashPath: trashRel}},
		IndexBefore: before, IndexAfter: emptyIndex(), CreatedAtMs: 1,
	}
	if err := writeContentTransaction(fx.gameDir, txn); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverAllContentTransactions(fx.root)
	if err != nil || recovered != 1 {
		t.Fatalf("启动恢复应处理删除事务: recovered=%d err=%v", recovered, err)
	}
	if body, readErr := os.ReadFile(filepath.Join(fx.gameDir, filepath.FromSlash(trashRel))); readErr != nil || string(body) != "deleted-content-bytes" {
		t.Fatalf("已成功删除并提交的内容必须留在回收站，实际 %q err=%v", body, readErr)
	}
	// 回收站列表仍应看到该条目（不得因恢复日志而被永久移除）。
	trashList, listErr := fx.service.ListContentTrash(InstanceRequest{InstanceID: testInstanceID})
	if listErr != nil || len(trashList.Items) != 1 || trashList.Items[0].OriginalFileName != "a.jar" {
		t.Fatalf("恢复后回收站应仍列出已删除内容: %+v err=%v", trashList, listErr)
	}
	if _, statErr := os.Stat(filepath.Join(fx.gameDir, "mods", "a.jar")); !os.IsNotExist(statErr) {
		t.Fatalf("已删除内容不应被恢复到原位置: %v", statErr)
	}
	indexOnDisk, idxErr := readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
	if idxErr != nil || len(indexOnDisk.Files) != 0 {
		t.Fatalf("索引应保持删除后的 IndexAfter: %+v err=%v", indexOnDisk, idxErr)
	}
	if _, logErr := os.Stat(contentTxnPath(fx.gameDir)); !os.IsNotExist(logErr) {
		t.Fatalf("恢复完成后事务日志应删除: %v", logErr)
	}
}

// TestRecoveryRemoveUncommittedRollsBackFromTrash 验证主动删除事务在索引未提交
// 前崩溃时回滚：从回收站移回原位置并恢复 IndexBefore。
func TestRecoveryRemoveUncommittedRollsBackFromTrash(t *testing.T) {
	fx, before, _ := recoveryFixture(t)
	trashRel := ".nv-content-trash/mods/1700-a.jar"
	writeFile(t, filepath.Join(fx.gameDir, filepath.FromSlash(trashRel)), []byte("original-mod"))
	if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), before); err != nil {
		t.Fatal(err)
	}
	txn := &contentTransaction{
		SchemaVersion: contentTxnSchemaVersion, ID: "1700", Operation: txnOperationRemove,
		InstanceID: testInstanceID, Phase: "moved-old",
		OldFiles:    []txnFile{{Path: "mods/a.jar", TrashPath: trashRel}},
		IndexBefore: before, IndexAfter: emptyIndex(), CreatedAtMs: 1,
	}
	if err := writeContentTransaction(fx.gameDir, txn); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverContentTransaction(fx.gameDir)
	if err != nil || !recovered {
		t.Fatalf("回滚失败: recovered=%v err=%v", recovered, err)
	}
	if body, readErr := os.ReadFile(filepath.Join(fx.gameDir, "mods", "a.jar")); readErr != nil || string(body) != "original-mod" {
		t.Fatalf("未提交删除应把文件从回收站移回原位置: %q err=%v", body, readErr)
	}
	if _, statErr := os.Stat(filepath.Join(fx.gameDir, filepath.FromSlash(trashRel))); !os.IsNotExist(statErr) {
		t.Fatalf("回滚后回收站临时条目应已移回: %v", statErr)
	}
	indexOnDisk, idxErr := readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
	if idxErr != nil || !indexesEqual(indexOnDisk, before) {
		t.Fatalf("回滚后索引应为 IndexBefore: %+v err=%v", indexOnDisk, idxErr)
	}
	if _, logErr := os.Stat(contentTxnPath(fx.gameDir)); !os.IsNotExist(logErr) {
		t.Fatalf("回滚完成后事务日志应删除: %v", logErr)
	}
}

// TestRecoveryInstallPreparedRemoveRollsBackWithoutDeletingUnmovedOldFile 验证
// 删除事务若在文件尚未移动（Phase=prepared，原文件仍在原位）时回滚，不会误删原文件。
func TestRecoveryRemovePreparedRollsBackWithoutDeletingUnmovedOldFile(t *testing.T) {
	fx, before, _ := recoveryFixture(t)
	writeFile(t, filepath.Join(fx.gameDir, "mods", "a.jar"), []byte("original-mod"))
	if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), before); err != nil {
		t.Fatal(err)
	}
	txn := &contentTransaction{
		SchemaVersion: contentTxnSchemaVersion, ID: "1700", Operation: txnOperationRemove,
		InstanceID: testInstanceID, Phase: "prepared",
		OldFiles:    []txnFile{{Path: "mods/a.jar", TrashPath: ".nv-content-trash/mods/1700-a.jar"}},
		IndexBefore: before, IndexAfter: emptyIndex(), CreatedAtMs: 1,
	}
	if err := writeContentTransaction(fx.gameDir, txn); err != nil {
		t.Fatal(err)
	}
	if recovered, err := RecoverContentTransaction(fx.gameDir); err != nil || !recovered {
		t.Fatalf("删除 prepared 事务应可安全回滚: recovered=%v err=%v", recovered, err)
	}
	if body, err := os.ReadFile(filepath.Join(fx.gameDir, "mods", "a.jar")); err != nil || string(body) != "original-mod" {
		t.Fatalf("尚未移动的原文件不得被删除或改写: %q %v", body, err)
	}
}
