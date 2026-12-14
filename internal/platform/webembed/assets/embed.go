package assets

import (
	"embed"
	"io/fs"
)

//go:embed all:dist all:scripts
var embeddedFS embed.FS

// DistFS 返回嵌入的 Vite 8 前端单页应用构建目录。
func DistFS() (fs.FS, error) {
	return fs.Sub(embeddedFS, "dist")
}

// ScriptsFS 返回嵌入的浏览器采集与录屏脚本目录。
func ScriptsFS() (fs.FS, error) {
	return fs.Sub(embeddedFS, "scripts")
}
