package engine

import (
	// 注册 Caddy 标准模块（HTTP 服务器、反向代理、headers、static_response、TLS、events、日志等）。
	// 腾讯云 DNS Provider 模块在本包 dnsmodule.go 中实现并注册。
	_ "github.com/caddyserver/caddy/v2/modules/standard"
)
