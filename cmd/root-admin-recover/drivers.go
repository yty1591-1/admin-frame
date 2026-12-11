package main

import (
	// 注册 database/sql 驱动（与 cmd/migrate 一致，仅用于运维 CLI）。
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
)
