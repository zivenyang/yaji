// Package migrations 内嵌 SQL 迁移文件。新增迁移必须新增文件，不得修改已执行过的文件。
package migrations

import "embed"

// FS 包含 migrations 目录下所有 .sql 文件。
//
//go:embed *.sql
var FS embed.FS
