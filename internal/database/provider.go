package database

import (
	"context"
	"database/sql"
)

// Provider 返回进程共享的数据库连接。
//
// 各业务包（instance / runtime / launch）都只需要这一个能力，统一使用该
// 类型别名表达注入点，避免在多个包里重复声明同一函数签名。
type Provider = func(ctx context.Context) (*sql.DB, error)
