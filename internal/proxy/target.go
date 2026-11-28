// Package proxy 实现反向代理服务的业务逻辑。
package proxy

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"proxygate/internal/apperr"
	"proxygate/internal/storage"
)

// 明确禁止访问的敏感地址（云厂商元数据等）。
var defaultBlockedCIDRs = []string{
	"169.254.0.0/16",   // 链路本地，含 169.254.169.254 元数据地址
	"100.100.100.200/32", // 阿里云元数据
	"fd00:ec2::254/128",  // AWS IPv6 元数据
	"0.0.0.0/32",       // 未指定地址
	"255.255.255.255/32",
	"224.0.0.0/4", // 组播
	"ff00::/8",    // IPv6 组播
	"fe80::/10",   // IPv6 链路本地
}

// 内网地址段：默认允许（管理员可以代理内网服务），可通过设置关闭。
var privateCIDRs = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "fc00::/7", "127.0.0.0/8", "::1/128",
}

// TargetPolicy 目标校验策略。
type TargetPolicy struct {
	AllowPrivate      bool
	ExtraBlockedCIDRs []string
	// SelfPorts 本进程监听端口，用于阻止代理指回自身。
	SelfPorts []int
	// RegisteredDomains 已注册的域名，用于阻止代理循环。
	RegisteredDomains []string
}

// ValidateTarget 校验代理目标，返回解析到的 IP 列表与提示信息。
//
// 校验在保存时与每次配置加载前都会执行，用于降低 DNS 重绑定与代理循环风险。
func ValidateTarget(ctx context.Context, policy TargetPolicy, scheme, host string, port int) ([]string, []string, error) {
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	if scheme != "http" && scheme != "https" {
		return nil, nil, apperr.BadRequest("目标协议只能是 HTTP 或 HTTPS")
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, nil, apperr.BadRequest("目标地址不能为空")
	}
	if strings.ContainsAny(host, "/:@ ") || strings.Contains(host, "://") {
		return nil, nil, apperr.BadRequest("目标地址只填写 IP 或主机名，不要包含协议、端口或路径")
	}
	if port < 1 || port > 65535 {
		return nil, nil, apperr.BadRequest("目标端口需在 1-65535 之间")
	}

	blocked, err := parseCIDRs(defaultBlockedCIDRs)
	if err != nil {
		return nil, nil, apperr.Internal("内置敏感地址段解析失败", err)
	}
	extra, err := parseCIDRs(policy.ExtraBlockedCIDRs)
	if err != nil {
		return nil, nil, apperr.BadRequest("自定义禁止地址段格式无效: " + err.Error())
	}
	blocked = append(blocked, extra...)
	private, _ := parseCIDRs(privateCIDRs)

	// 目标是否与已注册域名冲突（形成代理循环）。
	lowerHost := strings.ToLower(host)
	for _, d := range policy.RegisteredDomains {
		if d != "" && strings.EqualFold(d, lowerHost) {
			return nil, nil, apperr.BadRequest("目标地址不能是本系统管理的域名，否则会形成代理循环")
		}
	}

	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		if err := validateHostname(host); err != nil {
			return nil, nil, err
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		addrs, err := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
		if err != nil {
			return nil, nil, apperr.BadRequest(fmt.Sprintf("目标地址解析失败: %v", err))
		}
		if len(addrs) == 0 {
			return nil, nil, apperr.BadRequest("目标地址未解析到任何 IP")
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}

	resolved := make([]string, 0, len(ips))
	var warnings []string
	for _, ip := range ips {
		if inAny(ip, blocked) {
			return nil, nil, apperr.Forbidden(fmt.Sprintf("目标地址 %s 属于禁止访问的敏感地址段（如云服务器元数据接口）", ip))
		}
		if inAny(ip, private) {
			if !policy.AllowPrivate {
				return nil, nil, apperr.Forbidden(fmt.Sprintf("目标地址 %s 属于内网地址，当前已禁止代理内网服务", ip))
			}
			warnings = append(warnings, "目标为内网地址，请确认这是有意为之")
		}
		if isLocal(ip) {
			for _, p := range policy.SelfPorts {
				if p == port {
					return nil, nil, apperr.BadRequest(fmt.Sprintf("目标地址 %s:%d 指向本系统代理入口，会形成代理循环", ip, port))
				}
			}
		}
		resolved = append(resolved, ip.String())
	}
	return resolved, dedupe(warnings), nil
}

// CheckHealth 检测上游连通性：TCP 连接，HTTPS 目标额外做一次 TLS 握手。
func CheckHealth(ctx context.Context, scheme, host string, port int, serverName string, timeout time.Duration) (int64, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	start := time.Now()
	dialer := &net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return 0, err
	}
	defer conn.Close()
	latency := time.Since(start).Milliseconds()

	if strings.EqualFold(scheme, "https") {
		name := serverName
		if name == "" {
			name = host
		}
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: name,
			MinVersion: tls.VersionTLS12,
		})
		_ = tlsConn.SetDeadline(time.Now().Add(timeout))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return latency, fmt.Errorf("TLS 握手失败: %w", err)
		}
	}
	return latency, nil
}

func validateHostname(host string) error {
	if len(host) > 253 {
		return apperr.BadRequest("目标主机名过长")
	}
	labels := strings.Split(host, ".")
	for _, l := range labels {
		if l == "" {
			return apperr.BadRequest("目标主机名格式无效")
		}
		if len(l) > 63 {
			return apperr.BadRequest("目标主机名中存在过长标签")
		}
		for _, r := range l {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				continue
			}
			return apperr.BadRequest("目标主机名包含非法字符")
		}
	}
	return nil
}

func parseCIDRs(in []string) ([]*net.IPNet, error) {
	out := make([]*net.IPNet, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			ip := net.ParseIP(s)
			if ip == nil {
				return nil, fmt.Errorf("%s 不是合法的 IP 或 CIDR", s)
			}
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}
		_, ipnet, err := net.ParseCIDR(s)
		if err != nil {
			return nil, fmt.Errorf("%s 不是合法的 CIDR", s)
		}
		out = append(out, ipnet)
	}
	return out, nil
}

func inAny(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func isLocal(ip net.IP) bool {
	if ip.IsLoopback() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.Equal(ip) {
			return true
		}
	}
	return false
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// ResolveTLSMode 解析代理最终生效的 HTTPS 策略。
//
// 返回 resolved（off/auto/wildcard/manual）与实际使用的证书 ID（0 表示由 Caddy 自动申请）。
func ResolveTLSMode(p *storage.ProxyService, base *storage.BaseDomain, baseDefault string, certs []storage.Certificate) (string, int64) {
	mode := p.TLSMode
	if mode == "" || mode == storage.TLSInherit {
		if base != nil && base.DefaultTLSStrategy != "" && base.DefaultTLSStrategy != storage.TLSInherit {
			mode = base.DefaultTLSStrategy
		} else {
			mode = baseDefault
		}
	}
	switch mode {
	case storage.TLSOff:
		return storage.TLSOff, 0
	case storage.TLSManual:
		if cert := findManualCert(certs, p); cert != nil {
			return storage.TLSManual, cert.ID
		}
		return storage.TLSOff, 0
	case storage.TLSWildcard:
		if cert := findWildcardCert(certs, p.FullDomain); cert != nil {
			return storage.TLSWildcard, cert.ID
		}
		// 没有可用泛域名证书时，回落到自动申请策略。
		return storage.TLSAuto, 0
	default:
		return storage.TLSAuto, 0
	}
}

func findManualCert(certs []storage.Certificate, p *storage.ProxyService) *storage.Certificate {
	if p.CertificateID != nil {
		for i := range certs {
			c := &certs[i]
			if c.ID == *p.CertificateID && certUsable(c) && certCovers(c, p.FullDomain) {
				return c
			}
		}
		return nil
	}
	for i := range certs {
		c := &certs[i]
		if c.Type == storage.CertManual && certUsable(c) && certCovers(c, p.FullDomain) {
			return c
		}
	}
	return nil
}

func findWildcardCert(certs []storage.Certificate, fullDomain string) *storage.Certificate {
	for i := range certs {
		c := &certs[i]
		if c.Type != storage.CertWildcard || !certUsable(c) {
			continue
		}
		for _, name := range c.SANList() {
			if certNameCovers(name, fullDomain) {
				return c
			}
		}
		if certNameCovers(c.PrimaryDomain, fullDomain) {
			return c
		}
	}
	return nil
}

// certUsable 判断证书当前是否可用于提供服务。
//
// 续期/等待重新验证期间，旧证书仍然有效，必须继续对外提供，否则会造成 HTTPS 中断。
func certUsable(c *storage.Certificate) bool {
	if c.CertPath == "" || c.KeyPath == "" {
		return c.Status == storage.CertStatusIssued && c.Type == storage.CertWildcard && c.NotAfter == nil
	}
	if c.NotAfter != nil && time.Now().After(*c.NotAfter) {
		return false
	}
	switch c.Status {
	case storage.CertStatusIssued, storage.CertStatusRenewing, storage.CertStatusAwaitingDNS:
		return true
	default:
		return false
	}
}

func certCovers(c *storage.Certificate, host string) bool {
	for _, name := range c.SANList() {
		if certNameCovers(name, host) {
			return true
		}
	}
	return certNameCovers(c.PrimaryDomain, host)
}

func certNameCovers(certName, host string) bool {
	certName = strings.ToLower(certName)
	host = strings.ToLower(host)
	if certName == host {
		return true
	}
	if !strings.HasPrefix(certName, "*.") {
		return false
	}
	suffix := certName[1:]
	if !strings.HasSuffix(host, suffix) {
		return false
	}
	rest := strings.TrimSuffix(host, suffix)
	return rest != "" && !strings.Contains(rest, ".")
}

// ErrUniqueViolation 判断是否为唯一索引冲突。
func ErrUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed")
}

// IsNotFound 判断是否为记录不存在。
func IsNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }
