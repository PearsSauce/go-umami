package segment

import (
	"embed"
	"io/fs"
)

//go:embed infrastructure/repository/migrations/*.sql
var rawMigrations embed.FS

// Migrations 导出 workspace.segment 分段与时间线标注迁移文件集合，由组合根按 AllModules 顺序执行。
var Migrations = mustSub(rawMigrations, "infrastructure/repository/migrations")

func mustSub(src embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(src, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
