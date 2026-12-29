// 本文件管理用户手动绑定的本机 Java。
//
// 与启动器下载的 Runtime 不同，本机 Java 不复制文件、也不归启动器删除；
// 这里只持久化「runtimeId → 用户明确选择的可执行文件」这条后端私有映射。
// 路径不进入 DTO、日志或错误文案，避免把用户名等本机信息带到前端。
package runtime

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"example.com/ninevoxel/launcher/internal/logging"
)

// legacyJavaPathProvider / clearLegacyJavaPath 由装配层注入，用于把旧的单一
// `launch.javaPath` 设置迁移为独立的本地 Runtime 绑定。
var (
	legacyJavaPathProvider func() string
	clearLegacyJavaPath    func() error
)

// SetLegacyJavaPathMigration 注入旧路径设置的读取与清除方法。
func SetLegacyJavaPathMigration(provider func() string, clear func() error) {
	legacyJavaPathProvider = provider
	clearLegacyJavaPath = clear
}

// registerLocalRuntime 校验并保存一个本机 Java，返回稳定的 runtimeId。
//
// 同一个可执行文件只保留最新探测到的一条记录；如果旧记录恰好是当前选中项，
// 新记录继承选中状态，避免用户升级同一路径下的 Java 后丢失选择。
func registerLocalRuntime(rawPath string) (string, *AppError) {
	path, normalizeErr := filepath.Abs(strings.TrimSpace(rawPath))
	if normalizeErr != nil || strings.TrimSpace(rawPath) == "" {
		return "", newInputError(ErrorCodeRuntimeRequirement, messageRuntimeLocalPathRequired)
	}
	path = filepath.Clean(path)
	info, probeErr := probeJavaForLocalBinding(path)
	if probeErr != nil {
		return "", probeErr
	}
	nowMs := nowFunc().UnixMilli()
	row := runtimeRow{
		ID:           runtimeIDFor(path, info),
		Kind:         SourceLocal,
		MajorVersion: info.MajorVersion,
		FullVersion:  info.FullVersion,
		Platform:     currentPlatformName(),
		Arch:         info.Arch,
		Bitness:      bitnessValue(info.Bitness),
		Vendor:       info.Vendor,
		CreatedAtMs:  nowMs,
	}

	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return "", dbErr
	}
	tx, beginErr := db.BeginTx(context.Background(), nil)
	if beginErr != nil {
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// 找出所有指向同一可执行文件的旧本地记录。Windows 路径不区分大小写，
	// 因此比较使用与平台语义一致的规则。
	rows, queryErr := tx.QueryContext(
		context.Background(),
		`SELECT r.id, r.selected, p.java_path
		 FROM java_runtimes r
		 JOIN java_local_paths p ON p.runtime_id = r.id
		 WHERE r.kind = ?`,
		SourceLocal,
	)
	if queryErr != nil {
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	conflicts := make([]string, 0, 2)
	selected := false
	var selectedCount int
	if countErr := tx.QueryRowContext(
		context.Background(),
		`SELECT COUNT(*) FROM java_runtimes WHERE selected <> 0`,
	).Scan(&selectedCount); countErr != nil {
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	for rows.Next() {
		var id, existingPath string
		var isSelected int
		if scanErr := rows.Scan(&id, &isSelected, &existingPath); scanErr != nil {
			_ = rows.Close()
			return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
		}
		if !sameLocalJavaPath(existingPath, path) {
			continue
		}
		conflicts = append(conflicts, id)
		if isSelected != 0 || id == row.ID {
			selected = selected || isSelected != 0
		}
	}
	if iterErr := rows.Err(); iterErr != nil {
		_ = rows.Close()
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	_ = rows.Close()
	// 没有任何当前选中项时，首个手动绑定作为兜底默认值；已有选中项则保持不动。
	row.Selected = selected || selectedCount == 0

	for _, id := range conflicts {
		if _, deleteErr := tx.ExecContext(context.Background(), `DELETE FROM java_local_paths WHERE runtime_id = ?`, id); deleteErr != nil {
			return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
		}
		if _, deleteErr := tx.ExecContext(context.Background(), `DELETE FROM java_runtimes WHERE id = ? AND kind = ?`, id, SourceLocal); deleteErr != nil {
			return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
		}
	}
	if saveErr := saveRuntimeWith(context.Background(), tx, row); saveErr != nil {
		return "", saveErr
	}
	if _, execErr := tx.ExecContext(
		context.Background(),
		`INSERT INTO java_local_paths (runtime_id, java_path, created_at_ms)
		 VALUES (?, ?, ?)
		 ON CONFLICT(runtime_id) DO UPDATE SET java_path = excluded.java_path`,
		row.ID,
		path,
		nowMs,
	); execErr != nil {
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	invalidateRuntimeProbeCache()
	runtimeLog().Info("已绑定本机 Java", logging.Fields{
		Event: "runtime.local.bound",
		Attributes: map[string]string{
			"runtimeId":    row.ID,
			"majorVersion": strconv.Itoa(row.MajorVersion),
		},
	})
	return row.ID, nil
}

// RegisterLocalRuntime 添加一个本机 Java 绑定并返回最新列表。
//
// 每次调用只新增/刷新所选可执行文件的记录，不会清除其他已绑定版本。
func RegisterLocalRuntime(req RegisterLocalRuntimeRequest) (RuntimeList, *AppError) {
	if _, appErr := registerLocalRuntime(req.JavaPath); appErr != nil {
		return RuntimeList{}, appErr
	}
	return listRuntimesWithInstalled()
}

// UnregisterLocalRuntime 移除一个手动绑定的本机 Java，不删除磁盘文件。
func UnregisterLocalRuntime(req UnregisterLocalRuntimeRequest) (RuntimeList, *AppError) {
	runtimeID := strings.TrimSpace(req.RuntimeID)
	if runtimeID == "" {
		return RuntimeList{}, newInputError(ErrorCodeRuntimeRequirement, messageRuntimeUninstallIDRequired)
	}
	row, findErr := findRuntimeRow(context.Background(), runtimeID)
	if findErr != nil {
		return RuntimeList{}, findErr
	}
	if row == nil {
		return listRuntimesWithInstalled()
	}
	if row.Kind != SourceLocal {
		return RuntimeList{}, newInputError(ErrorCodeRuntimeRequirement, messageRuntimeLocalRemoveRejected)
	}
	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return RuntimeList{}, dbErr
	}
	tx, beginErr := db.BeginTx(context.Background(), nil)
	if beginErr != nil {
		return RuntimeList{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	defer func() {
		_ = tx.Rollback()
	}()
	if _, execErr := tx.ExecContext(context.Background(), `DELETE FROM java_local_paths WHERE runtime_id = ?`, runtimeID); execErr != nil {
		return RuntimeList{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	if _, execErr := tx.ExecContext(context.Background(), `DELETE FROM java_runtimes WHERE id = ? AND kind = ?`, runtimeID, SourceLocal); execErr != nil {
		return RuntimeList{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return RuntimeList{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	invalidateRuntimeProbeCache()
	runtimeLog().Info("已移除本机 Java 绑定", logging.Fields{
		Event:      "runtime.local.unbound",
		Attributes: map[string]string{"runtimeId": runtimeID},
	})
	return listRuntimesWithInstalled()
}

// localJavaPath 返回手动绑定保存的可执行文件路径；记录不存在时 ok=false。
func localJavaPath(runtimeID string) (string, bool, *AppError) {
	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return "", false, dbErr
	}
	var path string
	queryErr := db.QueryRowContext(
		context.Background(),
		`SELECT java_path FROM java_local_paths WHERE runtime_id = ?`,
		runtimeID,
	).Scan(&path)
	if errors.Is(queryErr, sql.ErrNoRows) {
		return "", false, nil
	}
	if queryErr != nil {
		return "", false, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeReadFailed, false)
	}
	path = strings.TrimSpace(path)
	return path, path != "", nil
}

// saveLocalJavaPathBinding 写入一条后端私有的本机 Java 路径映射。
func saveLocalJavaPathBinding(runtimeID, javaPath string, createdAtMs int64) *AppError {
	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return dbErr
	}
	if _, execErr := db.ExecContext(
		context.Background(),
		`INSERT INTO java_local_paths (runtime_id, java_path, created_at_ms)
		 VALUES (?, ?, ?)
		 ON CONFLICT(runtime_id) DO UPDATE SET java_path = excluded.java_path`,
		runtimeID,
		filepath.Clean(javaPath),
		createdAtMs,
	); execErr != nil {
		return newSystemError(ErrorCodeRuntimeInstall, messageRuntimeWriteFailed, false)
	}
	return nil
}

// RegisteredLocalJavaPaths 返回全部手动绑定的可执行文件路径。
func RegisteredLocalJavaPaths() []string {
	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return nil
	}
	rows, queryErr := db.QueryContext(
		context.Background(),
		`SELECT java_path FROM java_local_paths ORDER BY created_at_ms ASC, runtime_id ASC`,
	)
	if queryErr != nil {
		return nil
	}
	defer func() {
		_ = rows.Close()
	}()
	result := make([]string, 0, 4)
	for rows.Next() {
		var path string
		if scanErr := rows.Scan(&path); scanErr != nil {
			return result
		}
		if trimmed := strings.TrimSpace(path); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

// sameLocalJavaPath 按当前平台的文件路径语义比较两个路径。
func sameLocalJavaPath(left, right string) bool {
	left = filepath.Clean(strings.TrimSpace(left))
	right = filepath.Clean(strings.TrimSpace(right))
	if currentPlatformName() == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

// migrateLegacyLocalRuntime 把旧的单一 launch.javaPath 转为独立绑定。
//
// 旧记录里只有当前这一条路径可恢复；历史上被覆盖掉的路径从未保存，无法自动恢复。
// 迁移成功后由调用方清除旧设置，确保卸载某个绑定后不会再次被旧设置导入。
func migrateLegacyLocalRuntime() {
	rawPath := ""
	if legacyJavaPathProvider != nil {
		rawPath = strings.TrimSpace(legacyJavaPathProvider())
	}
	if rawPath == "" {
		cleanupPathlessLocalRuntimes()
		return
	}
	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return
	}
	var selectedLegacy int
	queryErr := db.QueryRowContext(
		context.Background(),
		`SELECT COUNT(*)
		 FROM java_runtimes r
		 WHERE r.kind = ? AND r.selected = 1
		   AND NOT EXISTS (SELECT 1 FROM java_local_paths p WHERE p.runtime_id = r.id)`,
		SourceLocal,
	).Scan(&selectedLegacy)
	if queryErr != nil {
		return
	}
	// 若旧记录已经指向当前路径，优先沿用它的选中状态。
	if selectedLegacy == 0 {
		_ = db.QueryRowContext(
			context.Background(),
			`SELECT COUNT(*)
			 FROM java_runtimes r
			 JOIN java_local_paths p ON p.runtime_id = r.id
			 WHERE r.kind = ? AND r.selected = 1`,
			SourceLocal,
		).Scan(&selectedLegacy)
	}
	newID, registerErr := registerLocalRuntime(rawPath)
	if registerErr != nil {
		runtimeLog().Warn("旧 Java 路径迁移失败", logging.Fields{
			Event:     "runtime.legacy_import_failed",
			ErrorCode: registerErr.Code,
		})
		return
	}
	if selectedLegacy > 0 {
		if _, selectErr := SelectRuntime(SelectRuntimeRequest{RuntimeID: newID}); selectErr != nil {
			runtimeLog().Warn("迁移后的 Java 选中失败", logging.Fields{
				Event:     "runtime.legacy_select_failed",
				ErrorCode: selectErr.Code,
			})
			return
		}
	}
	cleanupPathlessLocalRuntimes()
	if clearLegacyJavaPath != nil {
		if clearErr := clearLegacyJavaPath(); clearErr != nil {
			runtimeLog().Warn("清除旧 Java 路径设置失败", logging.Fields{
				Event:     "runtime.legacy_clear_failed",
				ErrorCode: ErrorCodeRuntimeInstall,
			})
		}
	}
}

// cleanupPathlessLocalRuntimes 删除无法定位可执行文件的旧本机记录。
func cleanupPathlessLocalRuntimes() {
	db, dbErr := runtimeDatabase()
	if dbErr != nil {
		return
	}
	_, _ = db.ExecContext(
		context.Background(),
		`DELETE FROM java_runtimes
		 WHERE kind = ? AND NOT EXISTS (
			SELECT 1 FROM java_local_paths p WHERE p.runtime_id = java_runtimes.id
		 )`,
		SourceLocal,
	)
}

// runtimeLocalPathProvider 由装配层注入，把已绑定的路径接入本机探测。
func SetLocalJavaPathProvider(provider func() []string) {
	localJavaPathProvider = provider
}

// localJavaPathProvider 返回手动绑定的全部路径。
var localJavaPathProvider func() []string
