// Package web 内嵌前端构建产物，生产环境无需 Node.js 运行时。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var assets embed.FS

// Dist 返回前端静态资源文件系统。
func Dist() (fs.FS, error) {
	return fs.Sub(assets, "dist")
}
