// Package webfs 提供内嵌的前端静态资源文件系统
package webfs

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var distFS embed.FS

// GetFileSystem 获取剥离了 dist 前缀的 http.FileSystem
func GetFileSystem() http.FileSystem {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	return http.FS(sub)
}

// ReadIndexHTML 读取内嵌的 index.html 字节内容
func ReadIndexHTML() ([]byte, error) {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return nil, err
	}
	return fs.ReadFile(sub, "index.html")
}

// Exists 检查某个相对路径在内嵌静态资源中是否存在
func Exists(name string) bool {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return false
	}
	f, err := sub.Open(name)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}
