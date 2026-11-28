package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

func baseSnapshot() *Snapshot {
	return &Snapshot{
		Settings:    settings.Default(),
		CertRoot:    "./testdata/certs",
		LogPath:     "./testdata/caddy.log",
		HTTPListen:  []string{"0.0.0.0:80"},
		HTTPSListen: []string{"0.0.0.0:443"},
		HTTPPort:    80,
		HTTPSPort:   443,
		Domains: []storage.BaseDomain{
			{ID: 1, Domain: "a.test.local", Enabled: true, DefaultTLSStrategy: storage.TLSAuto},
		},
	}
}

func routesOf(t *testing.T, cfg map[string]any, server string) []any {
	t.Helper()
	apps := cfg["apps"].(map[string]any)
	httpApp := apps["http"].(map[string]any)
	servers := httpApp["servers"].(map[string]any)
	srv, ok := servers[server].(map[string]any)
	if !ok {
		t.Fatalf("缺少服务器 %s", server)
	}
	routes, _ := srv["routes"].([]any)
	return routes
}

func TestBuildHTTPOnlyProxy(t *testing.T) {
	snap := baseSnapshot()
	snap.Proxies = []storage.ProxyService{{
		ID: 1, Name: "blog", BaseDomainID: 1, Subdomain: "blog",
		FullDomain: "blog.a.test.local", TargetScheme: "http", TargetHost: "10.0.0.2", TargetPort: 8080,
		Enabled: true, TLSMode: storage.TLSOff,
	}}
	res, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if res.Resolved[1] != storage.TLSOff {
		t.Errorf("TLSOff 策略解析错误: %s", res.Resolved[1])
	}
	if len(res.Hosts) != 1 || res.Hosts[0] != "blog.a.test.local" {
		t.Errorf("发布域名错误: %v", res.Hosts)
	}
	httpRoutes := routesOf(t, cfg, "proxy_http")
	if len(httpRoutes) != 2 {
		t.Fatalf("HTTP 路由数量应为 2（业务 + 404），实际 %d", len(httpRoutes))
	}
	httpsRoutes := routesOf(t, cfg, "proxy_https")
	if len(httpsRoutes) != 1 {
		t.Errorf("HTTPS 侧应只有兜底 404，实际 %d 条", len(httpsRoutes))
	}
	if err := Validate(cfg, snap); err != nil {
		t.Errorf("Validate 不应报错: %v", err)
	}
}

func TestBuildAutoProxyRedirect(t *testing.T) {
	snap := baseSnapshot()
	snap.Proxies = []storage.ProxyService{{
		ID: 2, Name: "app", BaseDomainID: 1, Subdomain: "app",
		FullDomain: "app.a.test.local", TargetScheme: "https", TargetHost: "10.0.0.3", TargetPort: 8443,
		Enabled: true, TLSMode: storage.TLSAuto,
	}}
	res, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if res.Resolved[2] != storage.TLSAuto {
		t.Errorf("auto 策略解析错误: %s", res.Resolved[2])
	}
	httpRoutes := routesOf(t, cfg, "proxy_http")
	// 跳转路由 + 404
	if len(httpRoutes) != 2 {
		t.Fatalf("HTTP 路由数量应为 2（跳转 + 404），实际 %d", len(httpRoutes))
	}
	first := httpRoutes[0].(map[string]any)
	handlers := first["handle"].([]any)
	h := handlers[0].(map[string]any)
	if h["handler"] != "static_response" || h["status_code"] != 308 {
		t.Errorf("首条应为 308 跳转，实际 %v", h)
	}
	httpsRoutes := routesOf(t, cfg, "proxy_https")
	if len(httpsRoutes) != 2 {
		t.Errorf("HTTPS 路由应为 业务 + 404 两条，实际 %d", len(httpsRoutes))
	}
	// 上游为 HTTPS 时必须带 transport.tls 且默认校验
	rp := handlersOfProxy(t, httpsRoutes[0])
	if rp["flush_interval"] != "-1s" {
		t.Errorf("应设置 flush_interval=-1s（SSE 支持）")
	}
	tr := rp["transport"].(map[string]any)
	tlsCfg, ok := tr["tls"].(map[string]any)
	if !ok {
		t.Fatal("HTTPS 上游应配置 transport.tls")
	}
	if tlsCfg["insecure_skip_verify"] != false {
		t.Error("默认必须校验上游证书")
	}
}

func handlersOfProxy(t *testing.T, route any) map[string]any {
	t.Helper()
	r := route.(map[string]any)
	handlers := r["handle"].([]any)
	last := handlers[len(handlers)-1].(map[string]any)
	if last["handler"] != "reverse_proxy" {
		t.Fatalf("最后一条 handler 应为 reverse_proxy，实际 %v", last["handler"])
	}
	return last
}

func TestBuildWildcardAutomate(t *testing.T) {
	snap := baseSnapshot()
	providerID := int64(9)
	snap.Credentials = map[int64]ProviderCredentials{providerID: {SecretID: "id", SecretKey: "key"}}
	snap.Certificates = []storage.Certificate{{
		ID: 5, Type: storage.CertWildcard, PrimaryDomain: "*.a.test.local",
		Status: storage.CertStatusIssued, DNSProviderID: &providerID,
	}}
	p := storage.ProxyService{
		ID: 3, Name: "w", BaseDomainID: 1, Subdomain: "w",
		FullDomain: "w.a.test.local", TargetScheme: "http", TargetHost: "10.0.0.4", TargetPort: 80,
		Enabled: true, TLSMode: storage.TLSWildcard,
	}
	snap.Proxies = []storage.ProxyService{p}

	res, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if res.Resolved[3] != storage.TLSWildcard {
		t.Fatalf("应解析为泛域名策略，实际 %s", res.Resolved[3])
	}
	tlsApp := cfg["apps"].(map[string]any)["tls"].(map[string]any)
	certs := tlsApp["certificates"].(map[string]any)
	automate, ok := certs["automate"].([]string)
	if !ok || len(automate) != 1 || automate[0] != "*.a.test.local" {
		t.Fatalf("automate 应只包含泛域名，实际 %v", certs["automate"])
	}
	policies := tlsApp["automation"].(map[string]any)["policies"].([]any)
	if len(policies) != 2 {
		t.Fatalf("应有泛域名策略 + 默认策略，实际 %d", len(policies))
	}
	first := policies[0].(map[string]any)
	issuer := first["issuers"].([]any)[0].(map[string]any)
	challenges := issuer["challenges"].(map[string]any)
	dnsCfg, ok := challenges["dns"].(map[string]any)
	if !ok {
		t.Fatal("泛域名策略必须使用 DNS-01")
	}
	provider := dnsCfg["provider"].(map[string]any)
	if provider["name"] != "tencentcloud" || provider["secret_id"] != "id" {
		t.Errorf("DNS Provider 配置错误: %v", provider)
	}
	if challenges["http"].(map[string]any)["disabled"] != true {
		t.Error("泛域名策略应禁用 HTTP-01")
	}
}

func TestBuildWildcardFallsBackToAuto(t *testing.T) {
	snap := baseSnapshot()
	// 没有可用泛域名证书
	snap.Proxies = []storage.ProxyService{{
		ID: 4, BaseDomainID: 1, Subdomain: "x", FullDomain: "x.a.test.local",
		TargetScheme: "http", TargetHost: "10.0.0.5", TargetPort: 80,
		Enabled: true, TLSMode: storage.TLSWildcard,
	}}
	res, _, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if res.Resolved[4] != storage.TLSAuto {
		t.Errorf("无泛域名证书时应回落到 auto，实际 %s", res.Resolved[4])
	}
}

func TestBuildManualCertLoadFiles(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "m.crt")
	keyPath := filepath.Join(dir, "m.key")
	if err := os.WriteFile(certPath, []byte("CERT"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, []byte("KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap := baseSnapshot()
	snap.CertRoot = dir
	certID := int64(7)
	snap.Certificates = []storage.Certificate{{
		ID: certID, Type: storage.CertManual, PrimaryDomain: "*.a.test.local",
		Status: storage.CertStatusIssued, CertPath: certPath, KeyPath: keyPath,
	}}
	snap.Proxies = []storage.ProxyService{{
		ID: 6, BaseDomainID: 1, Subdomain: "m", FullDomain: "m.a.test.local",
		TargetScheme: "http", TargetHost: "10.0.0.6", TargetPort: 80,
		Enabled: true, TLSMode: storage.TLSManual, CertificateID: &certID,
	}}
	res, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if res.Resolved[6] != storage.TLSManual {
		t.Fatalf("应解析为手动证书，实际 %s", res.Resolved[6])
	}
	tlsApp := cfg["apps"].(map[string]any)["tls"].(map[string]any)
	loadFiles, ok := tlsApp["certificates"].(map[string]any)["load_files"].([]any)
	if !ok || len(loadFiles) != 1 {
		t.Fatalf("应加载 1 个手动证书，实际 %v", loadFiles)
	}
	entry := loadFiles[0].(map[string]any)
	if entry["certificate"] != certPath || entry["key"] != keyPath {
		t.Errorf("load_files 路径错误: %v", entry)
	}
	if err := Validate(cfg, snap); err != nil {
		t.Errorf("Validate 不应报错: %v", err)
	}
}

func TestValidateMissingCertFile(t *testing.T) {
	snap := baseSnapshot()
	snap.Certificates = []storage.Certificate{{
		ID: 8, Type: storage.CertManual, PrimaryDomain: "*.a.test.local",
		Status: storage.CertStatusIssued, CertPath: "/nonexistent/x.crt", KeyPath: "/nonexistent/x.key",
	}}
	_, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if err := Validate(cfg, snap); err == nil {
		t.Fatal("证书文件缺失时 Validate 应报错")
	}
}

func TestBuildDisabledAndBaseOff(t *testing.T) {
	snap := baseSnapshot()
	snap.Proxies = []storage.ProxyService{
		{ID: 9, BaseDomainID: 1, Subdomain: "off", FullDomain: "off.a.test.local", TargetScheme: "http",
			TargetHost: "10.0.0.7", TargetPort: 80, Enabled: false, TLSMode: storage.TLSAuto},
		{ID: 10, BaseDomainID: 99, Subdomain: "orphan", FullDomain: "orphan.a.test.local", TargetScheme: "http",
			TargetHost: "10.0.0.8", TargetPort: 80, Enabled: true, TLSMode: storage.TLSAuto},
	}
	res, _, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if len(res.Hosts) != 0 {
		t.Errorf("禁用代理与禁用基础域名都不应发布，实际 %v", res.Hosts)
	}
	if res.Resolved[10] != storage.TLSOff {
		t.Errorf("基础域名不存在时应视为 off，实际 %s", res.Resolved[10])
	}
}

func TestBuildDuplicateHostRejected(t *testing.T) {
	snap := baseSnapshot()
	p := storage.ProxyService{BaseDomainID: 1, Subdomain: "dup", FullDomain: "dup.a.test.local",
		TargetScheme: "http", TargetHost: "10.0.0.9", TargetPort: 80, Enabled: true, TLSMode: storage.TLSOff}
	a, b := p, p
	a.ID, b.ID = 11, 12
	snap.Proxies = []storage.ProxyService{a, b}
	if _, _, err := Build(snap); err == nil {
		t.Fatal("重复域名应在编译阶段被拒绝")
	}
}

func TestConfigHasNoAdminEndpoint(t *testing.T) {
	snap := baseSnapshot()
	_, cfg, err := Build(snap)
	if err != nil {
		t.Fatal(err)
	}
	admin := cfg["admin"].(map[string]any)
	if admin["disabled"] != true {
		t.Error("必须禁用 Caddy Admin API")
	}
	if admin["config"].(map[string]any)["persist"] != false {
		t.Error("必须关闭配置自动保存，避免写到用户目录")
	}
	storageCfg := cfg["storage"].(map[string]any)
	if storageCfg["root"] != snap.CertRoot {
		t.Error("证书存储根目录应指向数据目录")
	}
	logging := cfg["logging"].(map[string]any)["logs"].(map[string]any)["default"].(map[string]any)
	writer := logging["writer"].(map[string]any)
	if writer["output"] != "proxygate" {
		t.Error("日志应写入内置 writer 模块")
	}
}

func TestBuildManualChallengeCertKeepsServingDuringRenewal(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "w.crt")
	keyPath := filepath.Join(dir, "w.key")
	for _, p := range []string{certPath, keyPath} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	notAfter := time.Now().Add(30 * 24 * time.Hour)
	certID := int64(21)
	snap := baseSnapshot()
	snap.CertRoot = dir
	// 手动 DNS 验证方式的泛域名证书，正处于“等待添加解析”的续期流程中
	snap.Certificates = []storage.Certificate{{
		ID: certID, Type: storage.CertWildcard, PrimaryDomain: "*.a.test.local",
		Status: storage.CertStatusAwaitingDNS, ChallengeMode: "manual",
		CertPath: certPath, KeyPath: keyPath, NotAfter: &notAfter,
		AutoRenew: false,
	}}
	snap.Proxies = []storage.ProxyService{{
		ID: 22, BaseDomainID: 1, Subdomain: "w", FullDomain: "w.a.test.local",
		TargetScheme: "http", TargetHost: "10.0.0.9", TargetPort: 80,
		Enabled: true, TLSMode: storage.TLSWildcard,
	}}

	res, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	if res.Resolved[22] != storage.TLSWildcard {
		t.Fatalf("续期期间应继续使用旧泛域名证书，实际 %s", res.Resolved[22])
	}
	tlsApp := cfg["apps"].(map[string]any)["tls"].(map[string]any)
	certs := tlsApp["certificates"].(map[string]any)
	if _, ok := certs["automate"]; ok {
		t.Error("手动验证方式的证书不应交给引擎自动签发")
	}
	loadFiles, ok := certs["load_files"].([]any)
	if !ok || len(loadFiles) != 1 {
		t.Fatalf("续期期间应继续加载旧证书文件，实际 %v", certs["load_files"])
	}
	if err := Validate(cfg, snap); err != nil {
		t.Errorf("Validate 不应报错: %v", err)
	}
}

func TestBuildExpiredManualCertNotLoaded(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "e.crt")
	keyPath := filepath.Join(dir, "e.key")
	for _, p := range []string{certPath, keyPath} {
		_ = os.WriteFile(p, []byte("x"), 0o600)
	}
	past := time.Now().Add(-24 * time.Hour)
	snap := baseSnapshot()
	snap.CertRoot = dir
	snap.Certificates = []storage.Certificate{{
		ID: 23, Type: storage.CertWildcard, PrimaryDomain: "*.a.test.local",
		Status: storage.CertStatusIssued, ChallengeMode: "manual",
		CertPath: certPath, KeyPath: keyPath, NotAfter: &past,
	}}
	_, cfg, err := Build(snap)
	if err != nil {
		t.Fatalf("Build 失败: %v", err)
	}
	tlsApp := cfg["apps"].(map[string]any)["tls"].(map[string]any)
	if certs, ok := tlsApp["certificates"].(map[string]any); ok {
		if _, has := certs["load_files"]; has {
			t.Error("已过期证书不应加载")
		}
	}
}
