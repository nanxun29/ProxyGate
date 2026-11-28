// Package version 保存构建期注入的版本信息。
package version

import "runtime"

// 这些变量由 -ldflags 注入，见 Makefile / scripts/build.sh。
var (
	Version   = "dev"
	Commit    = "none"
	BuildTime = "unknown"
)

// Info 返回版本信息。
func Info() map[string]string {
	return map[string]string{
		"version":   Version,
		"commit":    Commit,
		"buildTime": BuildTime,
		"goVersion": runtime.Version(),
	}
}
