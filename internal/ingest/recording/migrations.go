package recording

import (
	"embed"
	"io/fs"
)

//go:embed infrastructure/repository/migrations/*.sql
var rawMigrations embed.FS

// Migrations 导出 ingest.recording 泳道 2（录屏索引与热图采集）建表迁移集合。
var Migrations = mustSub(rawMigrations, "infrastructure/repository/migrations")

func mustSub(src embed.FS, dir string) fs.FS {
	sub, err := fs.Sub(src, dir)
	if err != nil {
		panic(err)
	}
	return sub
}
