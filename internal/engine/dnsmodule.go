package engine

import (
	"context"
	"fmt"

	"github.com/caddyserver/caddy/v2"
	"github.com/libdns/libdns"
	"github.com/libdns/tencentcloud"
)

// tencentCloudDNS 内置的腾讯云 DNSPod Caddy DNS Provider 模块。
//
// 直接封装 github.com/libdns/tencentcloud（DNSPod 官方 API 客户端），实现 libdns 接口，
// 从而以 Caddy 原生 DNS 模块的形式参与 ACME DNS-01 验证。模块在构建期集成，
// 用户无需在运行期安装任何插件。
//
// 未来新增服务商（Cloudflare、阿里云等）只需在此文件中追加同构实现并注册新的模块名。
type tencentCloudDNS struct {
	SecretID  string `json:"secret_id"`
	SecretKey string `json:"secret_key"`
	Region    string `json:"region,omitempty"`

	provider *tencentcloud.Provider
}

// CaddyModule 实现 caddy.Module。
func (*tencentCloudDNS) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "dns.providers.tencentcloud",
		New: func() caddy.Module { return new(tencentCloudDNS) },
	}
}

// Provision 实现 caddy.Provisioner。
func (t *tencentCloudDNS) Provision(_ caddy.Context) error {
	if t.SecretID == "" || t.SecretKey == "" {
		return fmt.Errorf("腾讯云 DNS 凭据缺失")
	}
	t.provider = &tencentcloud.Provider{
		SecretId:  t.SecretID,
		SecretKey: t.SecretKey,
		Region:    t.Region,
	}
	return nil
}

// Validate 实现 caddy.Validator。
func (t *tencentCloudDNS) Validate() error {
	if t.SecretID == "" || t.SecretKey == "" {
		return fmt.Errorf("腾讯云 DNS 凭据缺失")
	}
	return nil
}

// GetRecords 实现 libdns.RecordGetter。
func (t *tencentCloudDNS) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	return t.provider.GetRecords(ctx, zone)
}

// AppendRecords 实现 libdns.RecordAppender。
func (t *tencentCloudDNS) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	return t.provider.AppendRecords(ctx, zone, recs)
}

// SetRecords 实现 libdns.RecordSetter。
func (t *tencentCloudDNS) SetRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	return t.provider.SetRecords(ctx, zone, recs)
}

// DeleteRecords 实现 libdns.RecordDeleter。
func (t *tencentCloudDNS) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	return t.provider.DeleteRecords(ctx, zone, recs)
}

// 接口守卫。
var (
	_ caddy.Module          = (*tencentCloudDNS)(nil)
	_ caddy.Provisioner     = (*tencentCloudDNS)(nil)
	_ caddy.Validator       = (*tencentCloudDNS)(nil)
	_ libdns.RecordGetter   = (*tencentCloudDNS)(nil)
	_ libdns.RecordAppender = (*tencentCloudDNS)(nil)
	_ libdns.RecordSetter   = (*tencentCloudDNS)(nil)
	_ libdns.RecordDeleter  = (*tencentCloudDNS)(nil)
)

func init() {
	caddy.RegisterModule(&tencentCloudDNS{})
}
