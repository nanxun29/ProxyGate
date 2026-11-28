package certificate

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"proxygate/internal/apperr"
	"proxygate/internal/domain"
	"proxygate/internal/proxy"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

// Applier 由代理引擎实现。
type Applier interface {
	Apply(ctx context.Context, reason string) error
}

// Options 证书服务参数。
type Options struct {
	DB        *gorm.DB
	Settings  *settings.Service
	Applier   Applier
	CertRoot   string
	ImportDir  string
	SecretsDir string
	// ProviderReady 判断 DNS Provider 是否具备可用凭据。
	ProviderReady func(providerID int64) bool
}

// Service 证书服务。
type Service struct {
	opts Options
}

// New 创建证书服务。
func New(opts Options) *Service { return &Service{opts: opts} }

// Event 证书事件（来自 Caddy）。
type Event struct {
	Event      string
	Identifier string
	Issuer     string
	Error      string
	Renewal    bool
}

// ListQuery 列表查询。
type ListQuery struct {
	Type     string
	Status   string
	Keyword  string
	Page     int
	PageSize int
}

// List 分页查询证书，并统计关联代理数量。
func (s *Service) List(q ListQuery) ([]storage.Certificate, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 200 {
		q.PageSize = 20
	}
	tx := s.opts.DB.Model(&storage.Certificate{})
	if q.Type != "" {
		tx = tx.Where("type = ?", q.Type)
	}
	if q.Status != "" {
		tx = tx.Where("status = ?", q.Status)
	}
	if q.Keyword != "" {
		kw := "%" + strings.TrimSpace(q.Keyword) + "%"
		tx = tx.Where("name LIKE ? OR primary_domain LIKE ? OR san_domains LIKE ?", kw, kw, kw)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, apperr.Internal("统计证书失败", err)
	}
	var rows []storage.Certificate
	if err := tx.Order("id DESC").Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).Find(&rows).Error; err != nil {
		return nil, 0, apperr.Internal("读取证书失败", err)
	}
	counts, err := s.usageCounts()
	if err == nil {
		for i := range rows {
			rows[i].ProxyCount = counts[rows[i].ID]
		}
	}
	for i := range rows {
		rows[i].FillSAN()
	}
	return rows, total, nil
}

// Get 读取单个证书。
func (s *Service) Get(id int64) (*storage.Certificate, error) {
	var c storage.Certificate
	if err := s.opts.DB.First(&c, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperr.NotFound("证书不存在")
		}
		return nil, apperr.Internal("读取证书失败", err)
	}
	counts, err := s.usageCounts()
	if err == nil {
		c.ProxyCount = counts[c.ID]
	}
	c.FillSAN()
	return &c, nil
}

// RequestInput 申请证书入参。
type RequestInput struct {
	Type          string `json:"type"`
	ChallengeMode string `json:"challengeMode"`
	Domain        string `json:"domain"`
	BaseDomainID  int64  `json:"baseDomainId"`
	DNSProviderID int64  `json:"dnsProviderId"`
	Name          string `json:"name"`
	Remark        string `json:"remark"`
}

// Request 申请证书。申请动作只登记期望状态，实际签发由 Caddy 异步完成。
func (s *Service) Request(ctx context.Context, in RequestInput) (*storage.Certificate, error) {
	typ := strings.TrimSpace(in.Type)
	if strings.EqualFold(strings.TrimSpace(in.ChallengeMode), "manual") {
		return s.requestManual(ctx, in, typ)
	}
	switch typ {
	case storage.CertWildcard:
		return s.requestWildcard(ctx, in)
	case storage.CertACME:
		return s.requestSingle(ctx, in)
	default:
		return nil, apperr.BadRequest("证书类型无效，只能是 acme_single 或 acme_wildcard")
	}
}

func (s *Service) requestWildcard(ctx context.Context, in RequestInput) (*storage.Certificate, error) {
	if in.BaseDomainID <= 0 {
		return nil, apperr.BadRequest("请选择基础域名")
	}
	var base storage.BaseDomain
	if err := s.opts.DB.First(&base, in.BaseDomainID).Error; err != nil {
		return nil, apperr.BadRequest("基础域名不存在")
	}
	wildcard := domain.WildcardFor(base.Domain)

	var exist storage.Certificate
	if err := s.opts.DB.Where("type = ? AND primary_domain = ?", storage.CertWildcard, wildcard).First(&exist).Error; err == nil {
		return nil, apperr.Conflict("该基础域名的泛域名证书已存在，如需重新申请请使用重试操作")
	}

	providerID := in.DNSProviderID
	if providerID == 0 {
		set, err := s.opts.Settings.Get()
		if err != nil {
			return nil, apperr.Internal("读取系统设置失败", err)
		}
		providerID = set.DefaultDNSProviderID
	}
	if providerID <= 0 {
		return nil, apperr.BadRequest("泛域名证书需要 DNS-01 验证，请先在系统设置中配置 DNS Provider")
	}
	if s.opts.ProviderReady != nil && !s.opts.ProviderReady(providerID) {
		return nil, apperr.BadRequest("所选 DNS Provider 凭据不可用，请先完成配置检测")
	}

	now := time.Now().UTC()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = wildcard
	}
	row := &storage.Certificate{
		Name:          name,
		Type:          storage.CertWildcard,
		PrimaryDomain: wildcard,
		Status:        storage.CertStatusPending,
		AutoRenew:     true,
		BaseDomainID:  &base.ID,
		DNSProviderID: &providerID,
		RequestedAt:   &now,
		Remark:        strings.TrimSpace(in.Remark),
	}
	row.SetSANList([]string{wildcard})
	if err := s.opts.DB.Create(row).Error; err != nil {
		return nil, apperr.Internal("创建证书记录失败", err)
	}
	s.apply(ctx, "申请泛域名证书 "+wildcard)
	return s.Get(row.ID)
}

func (s *Service) requestSingle(ctx context.Context, in RequestInput) (*storage.Certificate, error) {
	host := domain.NormalizeDomain(in.Domain)
	if host == "" {
		return nil, apperr.BadRequest("请填写要申请证书的域名")
	}
	var p storage.ProxyService
	if err := s.opts.DB.Where("full_domain = ?", host).First(&p).Error; err != nil {
		return nil, apperr.BadRequest("该域名尚未注册为代理服务，只有已注册并启用 HTTPS 的域名才能申请证书")
	}
	var base storage.BaseDomain
	if err := s.opts.DB.First(&base, p.BaseDomainID).Error; err != nil {
		return nil, apperr.BadRequest("代理服务的基础域名不存在")
	}
	set, err := s.opts.Settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}
	certs := s.allCertificates()
	mode, _ := proxy.ResolveTLSMode(&p, &base, set.DefaultTLSStrategy, certs)
	switch mode {
	case storage.TLSOff:
		return nil, apperr.BadRequest("该代理的 HTTPS 策略为「关闭」，请先调整为自动申请或泛域名证书")
	case storage.TLSWildcard:
		return nil, apperr.BadRequest("该域名已由泛域名证书覆盖，无需单独申请")
	case storage.TLSManual:
		return nil, apperr.BadRequest("该代理使用手动导入证书，请勿单独申请")
	}
	if !p.Enabled {
		return nil, apperr.BadRequest("代理服务已禁用，启用后才能申请证书")
	}

	var exist storage.Certificate
	if err := s.opts.DB.Where("type = ? AND primary_domain = ?", storage.CertACME, host).First(&exist).Error; err == nil {
		if exist.Status == storage.CertStatusIssued {
			return &exist, nil
		}
		return nil, apperr.Conflict("该域名的证书申请已存在（状态：" + exist.Status + "），可使用重试操作")
	}

	now := time.Now().UTC()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = host
	}
	row := &storage.Certificate{
		Name:          name,
		Type:          storage.CertACME,
		PrimaryDomain: host,
		Status:        storage.CertStatusPending,
		AutoRenew:     true,
		RequestedAt:   &now,
		Remark:        strings.TrimSpace(in.Remark),
	}
	row.SetSANList([]string{host})
	if err := s.opts.DB.Create(row).Error; err != nil {
		return nil, apperr.Internal("创建证书记录失败", err)
	}
	s.apply(ctx, "申请证书 "+host)
	return s.Get(row.ID)
}

// Retry 重试失败的证书申请。
func (s *Service) Retry(ctx context.Context, id int64) (*storage.Certificate, error) {
	c, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if c.Type == storage.CertManual {
		return nil, apperr.BadRequest("手动导入的证书不支持自动重试，请使用替换功能")
	}
	if c.Status == storage.CertStatusIssued {
		return nil, apperr.Conflict("证书已签发，无需重试")
	}
	if c.ChallengeMode == "manual" {
		set, err := s.opts.Settings.Get()
		if err != nil {
			return nil, apperr.Internal("读取系统设置失败", err)
		}
		now := time.Now().UTC()
		if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
			"status":           storage.CertStatusPending,
			"last_error":       "",
			"requested_at":     now,
			"dns_record_name":  "",
			"dns_record_value": "",
			"await_until":      nil,
		}).Error; err != nil {
			return nil, apperr.Internal("更新证书状态失败", err)
		}
		s.startManualIssuance(id, c.PrimaryDomain, set, false)
		return s.Get(id)
	}
	if c.Type == storage.CertWildcard {
		if c.DNSProviderID == nil || (s.opts.ProviderReady != nil && !s.opts.ProviderReady(*c.DNSProviderID)) {
			return nil, apperr.BadRequest("泛域名证书需要可用的 DNS Provider，请先检查配置")
		}
	}
	// 限制重试频率，避免触发 CA 的申请频率限制。
	if c.RequestedAt != nil && time.Since(*c.RequestedAt) < 2*time.Minute && c.Status == storage.CertStatusIssuing {
		return nil, apperr.TooMany("证书正在申请中，请稍后再试")
	}
	now := time.Now().UTC()
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
		"status":       storage.CertStatusPending,
		"last_error":   "",
		"requested_at": now,
	}).Error; err != nil {
		return nil, apperr.Internal("更新证书状态失败", err)
	}
	s.apply(ctx, "重试证书申请 "+c.PrimaryDomain)
	return s.Get(id)
}

// ImportInput 手动导入证书入参。
type ImportInput struct {
	Name    string `json:"name"`
	CertPEM string `json:"certPem"`
	KeyPEM  string `json:"keyPem"`
	Remark  string `json:"remark"`
}

// Import 导入手动证书。
func (s *Service) Import(ctx context.Context, in ImportInput) (*storage.Certificate, error) {
	parsed, err := ParsePEM([]byte(in.CertPEM), []byte(in.KeyPEM))
	if err != nil {
		return nil, apperr.BadRequest(err.Error())
	}
	var dup int64
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("fingerprint = ?", parsed.Fingerprint).Count(&dup).Error; err != nil {
		return nil, apperr.Internal("检查证书是否重复失败", err)
	}
	if dup > 0 {
		return nil, apperr.Conflict("该证书已导入过")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = parsed.SANs[0]
	}
	primary := parsed.SANs[0]
	for _, n := range parsed.SANs {
		if !strings.HasPrefix(n, "*.") {
			primary = n
			break
		}
	}
	status := storage.CertStatusIssued
	if time.Now().After(parsed.NotAfter) {
		status = storage.CertStatusExpired
	}
	row := &storage.Certificate{
		Name:          name,
		Type:          storage.CertManual,
		PrimaryDomain: primary,
		Issuer:        parsed.Issuer,
		Serial:        parsed.Serial,
		NotBefore:     &parsed.NotBefore,
		NotAfter:      &parsed.NotAfter,
		Fingerprint:   parsed.Fingerprint,
		Status:        status,
		AutoRenew:     false,
		IssuedAt:      &parsed.NotBefore,
		Remark:        strings.TrimSpace(in.Remark),
	}
	row.SetSANList(parsed.SANs)
	if err := s.opts.DB.Create(row).Error; err != nil {
		return nil, apperr.Internal("创建证书记录失败", err)
	}
	paths, err := s.writeFiles(row.ID, parsed)
	if err != nil {
		_ = s.opts.DB.Delete(&storage.Certificate{}, row.ID).Error
		return nil, apperr.Internal("保存证书文件失败", err)
	}
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", row.ID).Updates(map[string]any{
		"cert_path": paths.cert, "key_path": paths.key,
	}).Error; err != nil {
		return nil, apperr.Internal("更新证书路径失败", err)
	}
	s.apply(ctx, "导入证书 "+name)
	return s.Get(row.ID)
}

// Replace 替换手动证书内容。
func (s *Service) Replace(ctx context.Context, id int64, certPEM, keyPEM, remark string) (*storage.Certificate, error) {
	c, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if c.Type != storage.CertManual {
		return nil, apperr.BadRequest("只有手动导入的证书支持替换内容，ACME 证书由 Caddy 自动续期")
	}
	parsed, err := ParsePEM([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return nil, apperr.BadRequest(err.Error())
	}
	// 已被代理引用的证书，替换后必须仍覆盖这些域名。
	users, err := s.ProxiesUsing(id)
	if err != nil {
		return nil, err
	}
	for _, p := range users {
		if !parsed.Covers(p.FullDomain) {
			return nil, apperr.BadRequest("新证书不覆盖仍在使用它的域名 " + p.FullDomain + "，请先调整相关代理")
		}
	}
	paths, err := s.writeFiles(id, parsed)
	if err != nil {
		return nil, apperr.Internal("保存证书文件失败", err)
	}
	status := storage.CertStatusIssued
	if time.Now().After(parsed.NotAfter) {
		status = storage.CertStatusExpired
	}
	updates := map[string]any{
		"issuer":      parsed.Issuer,
		"serial":      parsed.Serial,
		"not_before":  parsed.NotBefore,
		"not_after":   parsed.NotAfter,
		"fingerprint": parsed.Fingerprint,
		"status":      status,
		"san_domains": strings.Join(parsed.SANs, ","),
		"cert_path":   paths.cert,
		"key_path":    paths.key,
		"last_error":  "",
	}
	if remark != "" {
		updates["remark"] = strings.TrimSpace(remark)
	}
	row := &storage.Certificate{}
	row.SetSANList(parsed.SANs)
	updates["san_domains"] = row.SANDomains
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, apperr.Internal("更新证书失败", err)
	}
	s.apply(ctx, "替换证书 "+c.Name)
	return s.Get(id)
}

// Delete 删除证书。存在引用时拒绝删除。
func (s *Service) Delete(ctx context.Context, id int64) error {
	c, err := s.Get(id)
	if err != nil {
		return err
	}
	users, err := s.ProxiesUsing(id)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		names := make([]string, 0, len(users))
		for _, p := range users {
			names = append(names, p.FullDomain)
		}
		return apperr.Conflict("证书仍被代理服务引用（" + strings.Join(names, "、") + "），请先调整这些代理的 HTTPS 策略")
	}
	if c.CertPath != "" {
		_ = os.Remove(c.CertPath)
	}
	if c.KeyPath != "" {
		_ = os.Remove(c.KeyPath)
	}
	if err := s.opts.DB.Delete(&storage.Certificate{}, id).Error; err != nil {
		return apperr.Internal("删除证书失败", err)
	}
	s.apply(ctx, "删除证书 "+c.Name)
	return nil
}

// PEM 返回证书公钥内容（不含私钥）。
func (s *Service) PEM(id int64) (string, error) {
	c, err := s.Get(id)
	if err != nil {
		return "", err
	}
	if c.CertPath != "" {
		if b, err := os.ReadFile(c.CertPath); err == nil {
			return string(b), nil
		}
	}
	scanned, err := s.scanStorage()
	if err != nil {
		return "", apperr.Internal("扫描证书存储失败", err)
	}
	for _, sc := range scanned {
		if sc.parsed.Covers(c.PrimaryDomain) || strings.EqualFold(sc.parsed.SANs[0], c.PrimaryDomain) {
			b, err := os.ReadFile(sc.certPath)
			if err != nil {
				return "", apperr.Internal("读取证书文件失败", err)
			}
			return string(b), nil
		}
	}
	return "", apperr.NotFound("未在证书存储中找到该证书文件")
}

// ProxiesUsing 返回引用该证书的代理服务。
func (s *Service) ProxiesUsing(id int64) ([]storage.ProxyService, error) {
	c, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	var rows []storage.ProxyService
	if err := s.opts.DB.Where("certificate_id = ?", id).Find(&rows).Error; err != nil {
		return nil, apperr.Internal("查询关联代理失败", err)
	}
	if c.Type != storage.CertWildcard {
		return rows, nil
	}
	// 泛域名证书可能被「泛域名」策略的代理隐式使用。
	var all []storage.ProxyService
	if err := s.opts.DB.Find(&all).Error; err != nil {
		return nil, apperr.Internal("查询代理失败", err)
	}
	seen := map[int64]bool{}
	for _, r := range rows {
		seen[r.ID] = true
	}
	for _, p := range all {
		if seen[p.ID] {
			continue
		}
		mode := p.TLSMode
		if mode == storage.TLSWildcard || mode == storage.TLSInherit || mode == "" {
			for _, n := range c.SANList() {
				if parsedCovers(n, p.FullDomain) {
					rows = append(rows, p)
					break
				}
			}
		}
	}
	return rows, nil
}

// EnsureForProxy 确保自动申请策略的代理有对应的证书记录。
func (s *Service) EnsureForProxy(ctx context.Context, p *storage.ProxyService) error {
	if p == nil || !p.Enabled {
		return nil
	}
	var base storage.BaseDomain
	if err := s.opts.DB.First(&base, p.BaseDomainID).Error; err != nil {
		return nil
	}
	if !base.Enabled {
		return nil
	}
	set, err := s.opts.Settings.Get()
	if err != nil {
		return err
	}
	mode, _ := proxy.ResolveTLSMode(p, &base, set.DefaultTLSStrategy, s.allCertificates())
	if mode != storage.TLSAuto {
		return nil
	}
	var exist storage.Certificate
	err = s.opts.DB.Where("type = ? AND primary_domain = ?", storage.CertACME, p.FullDomain).First(&exist).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	now := time.Now().UTC()
	row := &storage.Certificate{
		Name:          p.FullDomain,
		Type:          storage.CertACME,
		PrimaryDomain: p.FullDomain,
		Status:        storage.CertStatusPending,
		AutoRenew:     true,
		RequestedAt:   &now,
	}
	row.SetSANList([]string{p.FullDomain})
	return s.opts.DB.Create(row).Error
}

// EnsureAll 为全部代理补齐证书记录，启动时调用。
func (s *Service) EnsureAll(ctx context.Context) {
	s.failStaleManual()
	var rows []storage.ProxyService
	if err := s.opts.DB.Find(&rows).Error; err != nil {
		return
	}
	for i := range rows {
		_ = s.EnsureForProxy(ctx, &rows[i])
	}
}

// OnEvent 处理 Caddy 证书事件。
func (s *Service) OnEvent(evt Event) {
	identifier := strings.ToLower(strings.TrimSpace(evt.Identifier))
	if identifier == "" {
		return
	}
	var row storage.Certificate
	err := s.opts.DB.Where("primary_domain = ?", identifier).First(&row).Error
	if err != nil {
		// 事件可能来自未登记域名（例如 Caddy 为已加载配置签发的内部证书），忽略即可。
		return
	}
	updates := map[string]any{}
	switch evt.Event {
	case "obtaining":
		updates["status"] = storage.CertStatusIssuing
		updates["last_error"] = ""
	case "obtained":
		updates["status"] = storage.CertStatusIssued
		updates["last_error"] = ""
		now := time.Now().UTC()
		updates["issued_at"] = now
		if evt.Renewal {
			updates["renewed_at"] = now
		}
	case "failed":
		updates["status"] = storage.CertStatusFailed
		updates["last_error"] = truncate(evt.Error, 1000)
		slog.Warn("证书申请失败", "domain", identifier, "error", truncate(evt.Error, 200))
	default:
		return
	}
	if len(updates) == 0 {
		return
	}
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", row.ID).Updates(updates).Error; err != nil {
		slog.Warn("更新证书状态失败", "error", err)
	}
}

// Reconcile 以真实证书文件为准对账证书状态。
func (s *Service) Reconcile(ctx context.Context) {
	scanned, err := s.scanStorage()
	if err != nil {
		slog.Warn("扫描证书存储失败", "error", err)
		return
	}
	var rows []storage.Certificate
	if err := s.opts.DB.Find(&rows).Error; err != nil {
		return
	}
	now := time.Now().UTC()
	for i := range rows {
		c := &rows[i]
		if c.Type == storage.CertManual {
			s.reconcileManual(c, now)
			continue
		}
		var match *scannedCert
		for j := range scanned {
			if scanned[j].parsed.Covers(c.PrimaryDomain) || strings.EqualFold(scanned[j].parsed.SANs[0], c.PrimaryDomain) {
				match = &scanned[j]
				break
			}
		}
		if match == nil {
			// 未找到证书文件：超时未签发则标记失败，已签发但过期的标记过期。
			if (c.Status == storage.CertStatusPending || c.Status == storage.CertStatusIssuing) &&
				c.RequestedAt != nil && now.Sub(*c.RequestedAt) > 15*time.Minute {
				_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", c.ID).Updates(map[string]any{
					"status":     storage.CertStatusFailed,
					"last_error": "超过 15 分钟仍未获取到证书，请检查域名解析、80 端口连通性与 ACME 配置",
				}).Error
			}
			if c.Status == storage.CertStatusIssued && c.NotAfter != nil && now.After(*c.NotAfter) {
				_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", c.ID).Update("status", storage.CertStatusExpired).Error
			}
			continue
		}
		p := match.parsed
		status := storage.CertStatusIssued
		if now.After(p.NotAfter) {
			status = storage.CertStatusExpired
		}
		updates := map[string]any{
			"issuer":      p.Issuer,
			"serial":      p.Serial,
			"not_before":  p.NotBefore,
			"not_after":   p.NotAfter,
			"fingerprint": p.Fingerprint,
			"status":      status,
			"cert_path":   match.certPath,
			"key_path":    match.keyPath,
			"last_error":  "",
		}
		if c.Serial != "" && c.Serial != p.Serial {
			updates["renewed_at"] = now
			slog.Info("检测到证书已续期", "domain", c.PrimaryDomain, "serial", p.Serial)
		}
		if c.IssuedAt == nil {
			updates["issued_at"] = p.NotBefore
		}
		if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", c.ID).Updates(updates).Error; err != nil {
			slog.Warn("更新证书元数据失败", "error", err)
		}
	}
	_ = ctx
}

func (s *Service) reconcileManual(c *storage.Certificate, now time.Time) {
	if c.CertPath == "" || c.KeyPath == "" {
		return
	}
	if _, err := os.Stat(c.CertPath); err != nil {
		_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", c.ID).Updates(map[string]any{
			"status":     storage.CertStatusFailed,
			"last_error": "证书文件缺失，请重新导入",
		}).Error
		return
	}
	if c.NotAfter != nil && now.After(*c.NotAfter) {
		if c.Status != storage.CertStatusExpired {
			_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", c.ID).Update("status", storage.CertStatusExpired).Error
		}
	}
}

type scannedCert struct {
	certPath string
	keyPath  string
	parsed   *Parsed
}

// scanStorage 递归扫描 Caddy 证书存储，解析真实证书内容。
//
// 不依赖目录命名规则（issuer key、通配符目录名可能被转义），直接按证书 SAN 匹配。
func (s *Service) scanStorage() ([]scannedCert, error) {
	root := filepath.Join(s.opts.CertRoot, "certificates")
	if _, err := os.Stat(root); err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []scannedCert
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".crt") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		parsed, err := ParseCertOnly(b)
		if err != nil {
			return nil
		}
		keyPath := strings.TrimSuffix(path, ".crt") + ".key"
		if _, err := os.Stat(keyPath); err != nil {
			keyPath = ""
		}
		out = append(out, scannedCert{certPath: path, keyPath: keyPath, parsed: parsed})
		return nil
	})
	return out, err
}

// ParseCertOnly 只解析证书（不需要私钥），用于扫描 Caddy 存储。
func ParseCertOnly(certPEM []byte) (*Parsed, error) {
	out := &Parsed{}
	rest := certPEM
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			continue
		}
		out.Chain = append(out.Chain, c)
	}
	if len(out.Chain) == 0 {
		return nil, fmt.Errorf("未找到证书")
	}
	leaf := out.Chain[0]
	out.Leaf = leaf
	out.NotBefore = leaf.NotBefore
	out.NotAfter = leaf.NotAfter
	out.Issuer = leaf.Issuer.CommonName
	out.Serial = leaf.SerialNumber.Text(16)
	sans := append([]string{}, leaf.DNSNames...)
	if len(sans) == 0 && leaf.Subject.CommonName != "" {
		sans = []string{leaf.Subject.CommonName}
	}
	sort.Strings(sans)
	out.SANs = dedupeStrings(sans)
	return out, nil
}

type filePaths struct {
	cert string
	key  string
}

func (s *Service) writeFiles(id int64, p *Parsed) (filePaths, error) {
	if err := os.MkdirAll(s.opts.ImportDir, 0o700); err != nil {
		return filePaths{}, err
	}
	base := filepath.Join(s.opts.ImportDir, fmt.Sprintf("%d", id))
	certPath := base + ".crt"
	keyPath := base + ".key"
	if err := writeFileAtomic(certPath, p.CertPEM, 0o600); err != nil {
		return filePaths{}, err
	}
	if err := writeFileAtomic(keyPath, p.KeyPEM, 0o600); err != nil {
		return filePaths{}, err
	}
	return filePaths{cert: certPath, key: keyPath}, nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Service) allCertificates() []storage.Certificate {
	var rows []storage.Certificate
	_ = s.opts.DB.Find(&rows).Error
	return rows
}

func (s *Service) usageCounts() (map[int64]int64, error) {
	var all []storage.ProxyService
	if err := s.opts.DB.Select("id", "certificate_id", "tls_mode", "full_domain").Find(&all).Error; err != nil {
		return nil, err
	}
	out := map[int64]int64{}
	certs := s.allCertificates()
	byID := map[int64]*storage.Certificate{}
	for i := range certs {
		byID[certs[i].ID] = &certs[i]
	}
	for _, p := range all {
		if p.CertificateID != nil {
			out[*p.CertificateID]++
			continue
		}
		if p.TLSMode != storage.TLSWildcard && p.TLSMode != storage.TLSInherit && p.TLSMode != "" {
			continue
		}
		for _, c := range certs {
			if c.Type != storage.CertWildcard || c.Status != storage.CertStatusIssued {
				continue
			}
			if parsedCovers(c.PrimaryDomain, p.FullDomain) {
				out[c.ID]++
				break
			}
		}
	}
	return out, nil
}

func parsedCovers(certName, host string) bool {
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

func (s *Service) apply(ctx context.Context, reason string) {
	if s.opts.Applier == nil {
		return
	}
	_ = s.opts.Applier.Apply(ctx, reason)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
