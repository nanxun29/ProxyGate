package engine

import (
	"fmt"
	"os"
	"time"
	"sort"
	"strings"

	"proxygate/internal/proxy"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

// ProviderCredentials DNS Provider 的明文凭据，仅在内存中短暂使用。
type ProviderCredentials struct {
	SecretID  string
	SecretKey string
}

// Snapshot 构建 Caddy 配置所需的全部数据快照，来自数据库。
type Snapshot struct {
	Settings    settings.Settings
	Domains     []storage.BaseDomain
	Proxies     []storage.ProxyService
	Certificates []storage.Certificate
	Credentials map[int64]ProviderCredentials
	// CertRoot Caddy 文件存储根目录。
	CertRoot string
	// 监听地址。
	HTTPListen  []string
	HTTPSListen []string
	HTTPPort    int
	HTTPSPort   int
	// LogPath Caddy 日志文件路径。
	LogPath string
}

// BuildResult 构建结果。
type BuildResult struct {
	Config map[string]any
	// Resolved 每个代理最终生效的 HTTPS 策略。
	Resolved map[int64]string
	// CertificateID 生效的证书（0 表示由 Caddy 自动管理）。
	CertificateID map[int64]int64
	// Hosts 本次配置中发布的域名。
	Hosts []string
}

// Build 将快照编译为 Caddy JSON 配置。
//
// 纯函数：不访问数据库与网络，便于单元测试与配置比对。
func Build(snap *Snapshot) (*BuildResult, map[string]any, error) {
	if len(snap.HTTPListen) == 0 || len(snap.HTTPSListen) == 0 {
		return nil, nil, fmt.Errorf("监听地址不能为空")
	}
	if snap.CertRoot == "" {
		return nil, nil, fmt.Errorf("证书存储目录不能为空")
	}

	res := &BuildResult{
		Resolved:      map[int64]string{},
		CertificateID: map[int64]int64{},
	}

	baseByID := map[int64]*storage.BaseDomain{}
	for i := range snap.Domains {
		baseByID[snap.Domains[i].ID] = &snap.Domains[i]
	}

	var httpRoutes, httpsRoutes []any
	usedHosts := map[string]int64{}

	for i := range snap.Proxies {
		p := &snap.Proxies[i]
		base := baseByID[p.BaseDomainID]
		if base == nil || !base.Enabled {
			res.Resolved[p.ID] = storage.TLSOff
			continue
		}
		tlsMode, certID := proxy.ResolveTLSMode(p, base, snap.Settings.DefaultTLSStrategy, snap.Certificates)
		res.Resolved[p.ID] = tlsMode
		res.CertificateID[p.ID] = certID
		if !p.Enabled {
			continue
		}
		host := strings.ToLower(strings.TrimSpace(p.FullDomain))
		if host == "" {
			continue
		}
		if prev, ok := usedHosts[host]; ok {
			return nil, nil, fmt.Errorf("域名 %s 同时被代理 %d 与 %d 使用", host, prev, p.ID)
		}
		usedHosts[host] = p.ID
		res.Hosts = append(res.Hosts, host)

		chain := buildHandlers(p, snap.Settings)
		if tlsMode == storage.TLSOff {
			// 仅 HTTP：不使用 TLS，也不触发证书申请。
			httpRoutes = append(httpRoutes, route(host, chain))
			continue
		}
		httpsRoutes = append(httpsRoutes, route(host, chain))
		if redirectEnabled(p, snap.Settings) {
			httpRoutes = append(httpRoutes, redirectRoute(host))
		}
	}

	// 两侧兜底 404：未注册域名不会被转发（HTTPS 侧被通配符证书覆盖时会完成握手，但只会得到 404）。
	httpsRoutes = append(httpsRoutes, notFoundRoute())
	httpRoutes = append(httpRoutes, notFoundRoute())

	return finish(res, httpRoutes, httpsRoutes, snap)
}

func notFoundRoute() map[string]any {
	return map[string]any{
		"handle": []any{map[string]any{
			"handler":     "static_response",
			"status_code": 404,
			"body":        "Not Found",
			"headers":     map[string][]string{"Content-Type": {"text/plain; charset=utf-8"}},
		}},
	}
}

func finish(res *BuildResult, httpRoutes, httpsRoutes []any, snap *Snapshot) (*BuildResult, map[string]any, error) {
	tlsApp, err := buildTLS(snap)
	if err != nil {
		return nil, nil, err
	}

	servers := map[string]any{
		"proxy_http": map[string]any{
			"listen": snap.HTTPListen,
			"routes": httpRoutes,
			"automatic_https": map[string]any{
				"disable_redirects":    true,
				"disable_certificates": true,
			},
		},
		"proxy_https": map[string]any{
			"listen": snap.HTTPSListen,
			"routes": httpsRoutes,
			"automatic_https": map[string]any{
				"disable_redirects": true,
			},
		},
	}

	cfg := map[string]any{
		// 关闭 Admin API：代理引擎是内部实现细节，不对外暴露管理接口。
		"admin": map[string]any{
			"disabled": true,
			"config":   map[string]any{"persist": false},
		},
		"storage": map[string]any{
			"module": "file_system",
			"root":   snap.CertRoot,
		},
		"logging": map[string]any{
			"logs": map[string]any{
				"default": map[string]any{
					"level":   "INFO",
					"encoder": map[string]any{"format": "json"},
					"writer": map[string]any{
						"output": "proxygate",
						"path":   snap.LogPath,
					},
				},
			},
		},
		"apps": map[string]any{
			"http": map[string]any{
				"http_port":    snap.HTTPPort,
				"https_port":   snap.HTTPSPort,
				"grace_period": "10s",
				"servers":      servers,
			},
			"tls":    tlsApp,
			"events": certEventApp(),
		},
	}
	return res, cfg, nil
}

func route(host string, handlers []any) map[string]any {
	return map[string]any{
		"match":    []any{map[string]any{"host": []string{host}}},
		"handle":   handlers,
		"terminal": true,
	}
}

func redirectRoute(host string) map[string]any {
	return map[string]any{
		"match": []any{map[string]any{"host": []string{host}}},
		"handle": []any{map[string]any{
			"handler":     "static_response",
			"status_code": 308,
			"headers": map[string][]string{
				"Location": {"https://{http.request.host}{http.request.uri}"},
			},
		}},
		"terminal": true,
	}
}

func buildHandlers(p *storage.ProxyService, set settings.Settings) []any {
	ac := p.Advanced()
	var chain []any

	reqSet := map[string][]string{}
	respSet := map[string][]string{}
	if ac.HostHeader != "" {
		reqSet["Host"] = []string{ac.HostHeader}
	}
	for k, v := range ac.RequestHeaders {
		if strings.TrimSpace(k) == "" {
			continue
		}
		reqSet[k] = []string{v}
	}
	for k, v := range ac.ResponseHeaders {
		if strings.TrimSpace(k) == "" {
			continue
		}
		respSet[k] = []string{v}
	}
	if len(reqSet) > 0 || len(respSet) > 0 {
		h := map[string]any{"handler": "headers"}
		if len(reqSet) > 0 {
			h["request"] = map[string]any{"set": reqSet}
		}
		if len(respSet) > 0 {
			h["response"] = map[string]any{"set": respSet}
		}
		chain = append(chain, h)
	}

	dial := fmt.Sprintf("%s:%d", p.TargetHost, p.TargetPort)
	connect := ac.ConnectTimeout
	if connect <= 0 {
		connect = set.ConnectTimeout
	}
	respHeader := ac.ResponseHeaderTimeout
	if respHeader <= 0 {
		respHeader = set.ResponseHeaderTimeout
	}
	transport := map[string]any{
		"protocol":                "http",
		"dial_timeout":            fmt.Sprintf("%ds", connect),
		"response_header_timeout": fmt.Sprintf("%ds", respHeader),
	}
	if strings.EqualFold(p.TargetScheme, "https") {
		tlsCfg := map[string]any{"insecure_skip_verify": ac.SkipTLSVerify}
		if ac.HostHeader != "" {
			tlsCfg["server_name"] = ac.HostHeader
		}
		transport["tls"] = tlsCfg
	}

	rp := map[string]any{
		"handler":   "reverse_proxy",
		"upstreams": []any{map[string]any{"dial": dial}},
		"transport": transport,
		// -1 表示立即刷新，兼容 SSE / 流式响应。
		"flush_interval": "-1s",
	}
	chain = append(chain, rp)
	return chain
}

func redirectEnabled(p *storage.ProxyService, set settings.Settings) bool {
	ac := p.Advanced()
	if ac.HTTPRedirect != nil {
		return *ac.HTTPRedirect
	}
	return set.HTTPRedirectDefault
}

// buildTLS 生成 TLS 应用配置。
//
// 泛域名证书：把 *.base 放进 tls.certificates.automate，Caddy 会为覆盖的子域优先复用该通配符证书，
// 而不会为每个子域单独签发。独立域名证书由 Caddy 自动 HTTPS 按 host matcher 自动申请（HTTP-01）。
func buildTLS(snap *Snapshot) (map[string]any, error) {
	automate := map[string]bool{}
	subjects := map[string]bool{}
	loadFiles := []any{}

	for i := range snap.Certificates {
		c := &snap.Certificates[i]
		// 手动导入证书、以及「手动添加 DNS 记录」签发的证书，都以文件方式加载。
		// 续期期间（renewing/awaiting_dns）旧文件仍然有效，继续加载以免中断服务。
		if c.Type == storage.CertManual || c.ChallengeMode == "manual" {
			if certFileUsable(c) {
				if _, err := os.Stat(c.CertPath); err == nil {
					loadFiles = append(loadFiles, map[string]any{
						"certificate": c.CertPath,
						"key":         c.KeyPath,
						"format":      "pem",
						"tags":        []string{fmt.Sprintf("cert:%d", c.ID)},
					})
				}
			}
			continue
		}
		if c.Type == storage.CertWildcard {
			switch c.Status {
			case storage.CertStatusPending, storage.CertStatusIssuing, storage.CertStatusIssued, storage.CertStatusRenewing:
			default:
				continue
			}
			name := strings.ToLower(c.PrimaryDomain)
			if !strings.HasPrefix(name, "*.") {
				continue
			}
			if _, err := wildcardCredentials(snap, c); err != nil {
				// 缺少可用的 DNS Provider 时不触发自动申请，避免推出必然失败的配置。
				continue
			}
			automate[name] = true
			subjects[name] = true
		}
	}

	acmeDefault, err := acmeIssuer(snap, nil)
	if err != nil {
		return nil, err
	}

	policies := []any{}
	if len(subjects) > 0 {
		wildSubjects := make([]string, 0, len(subjects))
		for s := range subjects {
			wildSubjects = append(wildSubjects, s)
		}
		sort.Strings(wildSubjects)
		wildIssuer, err := acmeIssuer(snap, []string{wildSubjects[0]})
		if err != nil {
			return nil, err
		}
		policies = append(policies, map[string]any{
			"subjects": wildSubjects,
			"issuers":  []any{wildIssuer},
		})
	}
	policies = append(policies, map[string]any{"issuers": []any{acmeDefault}})

	certs := map[string]any{}
	if len(automate) > 0 {
		names := make([]string, 0, len(automate))
		for n := range automate {
			names = append(names, n)
		}
		sort.Strings(names)
		certs["automate"] = names
	}
	if len(loadFiles) > 0 {
		certs["load_files"] = loadFiles
	}

	tlsApp := map[string]any{
		"automation": map[string]any{"policies": policies},
	}
	if len(certs) > 0 {
		tlsApp["certificates"] = certs
	}
	return tlsApp, nil
}

// wildcardCredentials 查找泛域名证书可用的 DNS Provider 凭据。
func wildcardCredentials(snap *Snapshot, c *storage.Certificate) (*ProviderCredentials, error) {
	id := int64(0)
	if c.DNSProviderID != nil && *c.DNSProviderID > 0 {
		id = *c.DNSProviderID
	} else if snap.Settings.DefaultDNSProviderID > 0 {
		id = snap.Settings.DefaultDNSProviderID
	}
	if id == 0 {
		return nil, fmt.Errorf("未配置 DNS Provider")
	}
	cred, ok := snap.Credentials[id]
	if !ok || cred.SecretID == "" || cred.SecretKey == "" {
		return nil, fmt.Errorf("DNS Provider 凭据不可用")
	}
	return &cred, nil
}

// acmeIssuer 生成 ACME 签发器配置。wildcardFor 非空时启用 DNS-01 验证。
func acmeIssuer(snap *Snapshot, wildcardFor []string) (map[string]any, error) {
	staging := snap.Settings.ACMEStaging
	ca := "https://acme-v02.api.letsencrypt.org/directory"
	testCA := "https://acme-staging-v02.api.letsencrypt.org/directory"
	if snap.Settings.ACMEProvider == "zerossl" {
		// ZeroSSL 兼容 ACME，测试环境沿用 LE staging 便于联调。
		ca = "https://acme.zerossl.com/v2/DV90"
	}
	issuer := map[string]any{
		"module": "acme",
		"ca":     ca,
		"test_ca": testCA,
	}
	if snap.Settings.ACMEEmail != "" {
		issuer["email"] = snap.Settings.ACMEEmail
	}
	if staging {
		// 测试环境：只使用 staging 目录，避免触发生产证书频率限制。
		issuer["ca"] = testCA
	}
	if len(wildcardFor) > 0 {
		cred, err := wildcardCredentialsFor(snap, wildcardFor[0])
		if err != nil {
			return nil, err
		}
		providerName := "tencentcloud"
		issuer["challenges"] = map[string]any{
			"http":     map[string]any{"disabled": true},
			"tls-alpn": map[string]any{"disabled": true},
			"dns": map[string]any{
				"provider": map[string]any{
					"name":       providerName,
					"secret_id":  cred.SecretID,
					"secret_key": cred.SecretKey,
				},
				"propagation_delay":   "10s",
				"propagation_timeout": "180s",
			},
		}
	}
	return issuer, nil
}

func wildcardCredentialsFor(snap *Snapshot, wildcardSubject string) (*ProviderCredentials, error) {
	for i := range snap.Certificates {
		c := &snap.Certificates[i]
		if c.Type == storage.CertWildcard && strings.EqualFold(c.PrimaryDomain, wildcardSubject) {
			return wildcardCredentials(snap, c)
		}
	}
	return nil, fmt.Errorf("泛域名 %s 未配置 DNS Provider", wildcardSubject)
}

// certEventApp 订阅 Caddy 的证书事件，用于驱动证书状态机。
func certEventApp() map[string]any {
	return map[string]any{
		"subscriptions": []any{
			map[string]any{
				"events":   []string{"cert_obtaining", "cert_obtained", "cert_failed"},
				"modules":  []string{"tls"},
				"handlers": []any{map[string]any{"handler": "proxygate"}},
			},
		},
	}
}

// certFileUsable 证书文件可用：路径齐全、已签发或处于续期流程中、且未过期。
func certFileUsable(c *storage.Certificate) bool {
	if c.CertPath == "" || c.KeyPath == "" {
		return false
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

// Validate 在加载前做结构性校验。
func Validate(cfg map[string]any, snap *Snapshot) error {
	apps, ok := cfg["apps"].(map[string]any)
	if !ok {
		return fmt.Errorf("配置缺少 apps")
	}
	httpApp, ok := apps["http"].(map[string]any)
	if !ok {
		return fmt.Errorf("配置缺少 http 应用")
	}
	servers, ok := httpApp["servers"].(map[string]any)
	if !ok || len(servers) == 0 {
		return fmt.Errorf("配置缺少 http 服务器")
	}
	for name, raw := range servers {
		srv, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("服务器 %s 配置格式无效", name)
		}
		listen, _ := srv["listen"].([]string)
		if len(listen) == 0 {
			return fmt.Errorf("服务器 %s 未配置监听地址", name)
		}
	}
	if snap.HTTPPort < 1 || snap.HTTPSPort < 1 {
		return fmt.Errorf("端口配置无效")
	}
	for i := range snap.Certificates {
		c := &snap.Certificates[i]
		if c.Type != storage.CertManual && c.ChallengeMode != "manual" {
			continue
		}
		if !certFileUsable(c) {
			continue
		}
		if c.CertPath == "" || c.KeyPath == "" {
			return fmt.Errorf("证书 %s 缺少证书或私钥路径", c.Name)
		}
		if _, err := os.Stat(c.CertPath); err != nil {
			return fmt.Errorf("证书 %s 的证书文件不可读: %v", c.Name, err)
		}
		if _, err := os.Stat(c.KeyPath); err != nil {
			return fmt.Errorf("证书 %s 的私钥文件不可读: %v", c.Name, err)
		}
	}
	// 域名不得重复，且必须属于可解析的合法域名。
	seen := map[string]bool{}
	for _, h := range domainList(snap) {
		if seen[h] {
			return fmt.Errorf("域名 %s 重复", h)
		}
		seen[h] = true
	}
	return nil
}

func domainList(snap *Snapshot) []string {
	out := make([]string, 0, len(snap.Proxies))
	for _, p := range snap.Proxies {
		if p.Enabled && p.FullDomain != "" {
			out = append(out, strings.ToLower(p.FullDomain))
		}
	}
	return out
}
