package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 启动阶段的锁顺序（不可倒置）：
//
//  1. 取得「迁移闸门锁」：位置在用户缓存目录的 NineVoxel-Launcher-Locks 下，
//     不在任何会被迁移移动的 AppRoot / data 目录内，也不随 AppRoot 从旧路径
//     变成新路径而改变。闸门锁的文件名由参与迁移的候选根路径哈希得到，因此
//     同一组数据根的所有进程竞争同一把锁，不同便携副本互不阻塞。
//  2. 在闸门锁保护下执行旧目录迁移。
//  3. 迁移完成后重新解析最终数据根，取得该最终数据根的 DataRoot 锁。
//  4. 只有最终 DataRoot 锁已持有，才释放闸门锁。
//
// 另一个常见错误是「先把 DataRoot 锁拿在旧路径上，再迁移」：锁文件位于旧 data
// 目录内，而迁移会整体改名/移动该目录，Windows 上会直接因打开句柄导致目录
// 无法移动，即使绕过也会在迁移后锁错目录。本函数既不在迁移前创建旧 data 锁，
// 也不让第二个进程在第一进程持有最终数据根锁时进入迁移。
//
// 对于已经迁移完成（最终数据根已存在且非空）的进程：取得闸门后先尝试获取
// 该数据根锁；拿不到说明已有启动器在运行，立即返回 ErrDataRootLocked，不再
// 执行任何迁移或日志复制。拿到后才在闸门内做无数据改动的兼容迁移。

// migrationGatePath 返回当前用户/这组候选数据根对应的迁移闸门锁路径。
func migrationGatePath() string {
	candidates := make([]string, 0, 4)
	if root := AppRoot(); root != "" {
		candidates = append(candidates, root)
	}
	candidates = append(candidates, legacyAppRoots()...)
	unique := make(map[string]string, len(candidates))
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		cleaned := filepath.Clean(candidate)
		if absolute, err := filepath.Abs(cleaned); err == nil {
			cleaned = absolute
		}
		unique[strings.ToLower(cleaned)] = cleaned
	}
	keys := make([]string, 0, len(unique))
	for key := range unique {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\x00")))
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "NineVoxel-Launcher-Locks", hex.EncodeToString(sum[:16])+".migration-gate.lock")
}

// AcquireStartupDataRootLock 按稳定顺序完成：迁移闸门 → 迁移 → 最终 DataRoot 锁。
//
// migrate 通常是 MigrateLegacyAppData；resolveDataRoot 通常是 artifact.DataRoot。
// 返回的锁指向迁移后的最终数据根，调用方负责 Release。
func AcquireStartupDataRootLock(
	migrate func() error,
	resolveDataRoot func() (string, error),
) (*DataRootLock, error) {
	return acquireStartupDataRootLock(migrate, resolveDataRoot, migrationGatePath())
}

func acquireStartupDataRootLock(
	migrate func() error,
	resolveDataRoot func() (string, error),
	gatePath string,
) (*DataRootLock, error) {
	if resolveDataRoot == nil {
		return nil, errors.New("无法解析数据目录，启动器无法继续。")
	}
	if gatePath == "" {
		return nil, errors.New("迁移闸门锁路径不可用。")
	}
	if err := os.MkdirAll(filepath.Dir(gatePath), 0o700); err != nil {
		return nil, errors.New("无法准备启动迁移锁目录。")
	}
	gate, err := acquireLockAtPath(gatePath)
	if err != nil {
		if errors.Is(err, ErrDataRootLocked) {
			return nil, ErrDataRootLocked
		}
		return nil, errors.New("无法获取启动迁移锁，请稍后重试。")
	}
	releaseGate := true
	defer func() {
		if releaseGate {
			_ = gate.Release()
		}
	}()

	// 迁移前解析当前候选数据根：若它已存在且非空，说明已是迁移后的可用数据根；
	// 先尝试拿它的数据根锁。拿不到就绝不执行迁移（避免与正在运行的进程并发
	// 写日志或数据）。不存在或为空时不创建锁文件，以免让迁移误判目标非空。
	currentRoot, resolveErr := resolveDataRoot()
	var preLock *DataRootLock
	if resolveErr == nil && currentRoot != "" {
		exists, empty, inspectErr := inspectDirectory(currentRoot)
		if inspectErr != nil {
			return nil, fmt.Errorf("无法检查数据目录：%w", inspectErr)
		}
		if exists && !empty {
			preLock, err = AcquireDataRootLock(currentRoot)
			if err != nil {
				return nil, err
			}
		}
	}

	if migrate != nil {
		if migrateErr := migrate(); migrateErr != nil {
			if preLock != nil {
				_ = preLock.Release()
			}
			return nil, fmt.Errorf("迁移应用数据目录失败：%w", migrateErr)
		}
	}

	finalRoot, finalErr := resolveDataRoot()
	if finalErr != nil || finalRoot == "" {
		if preLock != nil {
			_ = preLock.Release()
		}
		if finalErr != nil {
			return nil, fmt.Errorf("无法访问数据目录：%w", finalErr)
		}
		return nil, errors.New("无法访问数据目录，启动器无法继续。")
	}
	if preLock != nil && sameCleanPath(preLockRoot(preLock), finalRoot) {
		// 已在迁移前锁住同一个最终根：无需重复加锁；迁移期间闸门保证没有其他进程。
		return preLock, nil
	}
	finalLock, lockErr := AcquireDataRootLock(finalRoot)
	if lockErr != nil {
		if preLock != nil {
			_ = preLock.Release()
		}
		return nil, lockErr
	}
	if preLock != nil {
		_ = preLock.Release()
	}
	releaseGate = false
	_ = gate.Release()
	return finalLock, nil
}

// preLockRoot 从数据根锁文件的目录推导被锁定的数据根（锁文件位于其根目录下）。
func preLockRoot(lock *DataRootLock) string {
	if lock == nil {
		return ""
	}
	return filepath.Dir(lock.Path())
}

func sameCleanPath(left, right string) bool {
	if left == "" || right == "" {
		return false
	}
	return strings.EqualFold(filepath.Clean(left), filepath.Clean(right))
}
