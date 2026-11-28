package proxy

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"proxygate/internal/apperr"
	"proxygate/internal/domain"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

// Applier 由代理引擎实现。
type Applier interface {
	Apply(ctx context.Context, reason string) error
}

// Service 代理服务。
type Service struct {
	db       *gorm.DB
	settings *settings.Service
	domains  *domain.Service
	applier  Applier
	selfPorts []int
	certSync func(ctx context.Context, p *storage.ProxyService) error
}

// New 创建代理服务。
func New(db *gorm.DB, set *settings.Service, dom *domain.Service) *Service {
	return &Service{db: db, settings: set, domains: dom}
}

// SetApplier 注入配置加载器。
func (s *Service) SetApplier(a Applier) { s.applier = a }

// SetCertSync 注入证书记录同步逻辑，确保自动申请策略的代理有对应证书记录。
func (s *Service) SetCertSync(fn func(ctx context.Context, p *storage.ProxyService) error) {
	s.certSync = fn
}

// SetSelfPorts 设置本进程监听端口，用于代理循环校验。
func (s *Service) SetSelfPorts(ports []int) { s.selfPorts = ports }

// Input 新增/修改代理入参。
type Input struct {
	Name          string                `json:"name"`
	BaseDomainID  int64                 `json:"baseDomainId"`
	SubdomainMode string                `json:"subdomainMode"`
	Subdomain     string                `json:"subdomain"`
	TargetScheme  string                `json:"targetScheme"`
	TargetHost    string                `json:"targetHost"`
	TargetPort    int                   `json:"targetPort"`
	TLSMode       string                `json:"tlsMode"`
	CertificateID *int64                `json:"certificateId"`
	Enabled       bool                  `json:"enabled"`
	Remark        string                `json:"remark"`
	Advanced      storage.AdvancedConfig `json:"advanced"`
}

// ListQuery 列表查询条件。
type ListQuery struct {
	Keyword      string
	BaseDomainID int64
	Enabled      *bool
	TLSMode      string
	SyncStatus   string
	HealthStatus string
	Page         int
	PageSize     int
	SortBy       string
	SortOrder    string
}

// List 分页查询代理服务。
func (s *Service) List(q ListQuery) ([]storage.ProxyService, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 200 {
		q.PageSize = 20
	}
	tx := s.db.Model(&storage.ProxyService{})
	if q.Keyword != "" {
		kw := "%" + strings.TrimSpace(q.Keyword) + "%"
		tx = tx.Where("name LIKE ? OR full_domain LIKE ? OR target_host LIKE ?", kw, kw, kw)
	}
	if q.BaseDomainID > 0 {
		tx = tx.Where("base_domain_id = ?", q.BaseDomainID)
	}
	if q.Enabled != nil {
		tx = tx.Where("enabled = ?", *q.Enabled)
	}
	if q.TLSMode != "" {
		tx = tx.Where("tls_mode = ?", q.TLSMode)
	}
	if q.SyncStatus != "" {
		tx = tx.Where("sync_status = ?", q.SyncStatus)
	}
	if q.HealthStatus != "" {
		tx = tx.Where("health_status = ?", q.HealthStatus)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, apperr.Internal("统计代理服务失败", err)
	}
	sortBy := "id"
	switch q.SortBy {
	case "name", "full_domain", "created_at", "updated_at", "sync_status", "health_status":
		sortBy = q.SortBy
	}
	order := "DESC"
	if strings.EqualFold(q.SortOrder, "ascend") || strings.EqualFold(q.SortOrder, "asc") {
		order = "ASC"
	}
	var rows []storage.ProxyService
	err := tx.Preload("BaseDomain").Preload("Certificate").
		Order(sortBy + " " + order).
		Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).Find(&rows).Error
	if err != nil {
		return nil, 0, apperr.Internal("读取代理服务失败", err)
	}
	for i := range rows {
		rows[i].FillAdvanced()
	}
	return rows, total, nil
}

// Get 读取单个代理。
func (s *Service) Get(id int64) (*storage.ProxyService, error) {
	var p storage.ProxyService
	err := s.db.Preload("BaseDomain").Preload("Certificate").First(&p, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperr.NotFound("代理服务不存在")
		}
		return nil, apperr.Internal("读取代理服务失败", err)
	}
	p.FillAdvanced()
	return &p, nil
}

// Create 新增代理服务。
func (s *Service) Create(ctx context.Context, in Input) (*storage.ProxyService, error) {
	set, err := s.settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}
	base, err := s.baseDomain(in.BaseDomainID)
	if err != nil {
		return nil, err
	}
	name, err := validateName(in.Name)
	if err != nil {
		return nil, err
	}
	tlsMode, err := validateTLSMode(in.TLSMode, in.CertificateID)
	if err != nil {
		return nil, err
	}
	subMode := in.SubdomainMode
	if subMode == "" {
		subMode = "auto"
	}

	p := &storage.ProxyService{
		Name:          name,
		BaseDomainID:  base.ID,
		TargetScheme:  strings.ToLower(strings.TrimSpace(in.TargetScheme)),
		TargetHost:    strings.TrimSpace(in.TargetHost),
		TargetPort:    in.TargetPort,
		Enabled:       in.Enabled,
		TLSMode:       tlsMode,
		CertificateID: in.CertificateID,
		SyncStatus:    storage.SyncPending,
		HealthStatus:  storage.HealthUnknown,
		SubdomainMode: subMode,
		Remark:        strings.TrimSpace(in.Remark),
	}
	p.SetAdvanced(in.Advanced)

	resolvedIPs, err := s.validateTarget(ctx, set, p)
	if err != nil {
		return nil, err
	}
	p.ResolvedIPs = strings.Join(resolvedIPs, ",")

	if err := s.allocateAndInsert(ctx, set, p, base, in); err != nil {
		return nil, err
	}
	if err := s.validateCertificateRef(p); err != nil {
		_ = s.db.Delete(&storage.ProxyService{}, p.ID).Error
		return nil, err
	}
	s.syncCert(ctx, p)
	s.apply(ctx, "新增代理 "+p.FullDomain)
	return s.Get(p.ID)
}

// Update 修改代理服务。
func (s *Service) Update(ctx context.Context, id int64, in Input) (*storage.ProxyService, error) {
	cur, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	set, err := s.settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}
	base, err := s.baseDomain(in.BaseDomainID)
	if err != nil {
		return nil, err
	}
	name, err := validateName(in.Name)
	if err != nil {
		return nil, err
	}
	tlsMode, err := validateTLSMode(in.TLSMode, in.CertificateID)
	if err != nil {
		return nil, err
	}

	cur.Name = name
	cur.BaseDomainID = base.ID
	cur.TargetScheme = strings.ToLower(strings.TrimSpace(in.TargetScheme))
	cur.TargetHost = strings.TrimSpace(in.TargetHost)
	cur.TargetPort = in.TargetPort
	cur.Enabled = in.Enabled
	cur.TLSMode = tlsMode
	cur.CertificateID = in.CertificateID
	cur.Remark = strings.TrimSpace(in.Remark)
	if in.SubdomainMode != "" {
		cur.SubdomainMode = in.SubdomainMode
	}
	cur.SetAdvanced(in.Advanced)

	// 子域名变更需要重新校验唯一性。
	newSub := strings.TrimSpace(in.Subdomain)
	if newSub == "" {
		newSub = cur.Subdomain
	}
	newSub, err = domain.ValidateSubdomain(newSub)
	if err != nil {
		return nil, apperr.BadRequest(err.Error())
	}
	if set.IsReserved(newSub) {
		return nil, apperr.Conflict("子域名 " + newSub + " 属于保留名称，请更换")
	}
	newFull := domain.FullDomain(newSub, base.Domain)
	if newFull == base.Domain {
		return nil, apperr.BadRequest("子域名不能为空，否则会与基础域名冲突")
	}
	if newFull != cur.FullDomain {
		var dup int64
		if err := s.db.Model(&storage.ProxyService{}).Where("full_domain = ? AND id <> ?", newFull, cur.ID).Count(&dup).Error; err != nil {
			return nil, apperr.Internal("检查域名冲突失败", err)
		}
		if dup > 0 {
			return nil, apperr.Conflict("完整域名 " + newFull + " 已被占用")
		}
	}
	cur.Subdomain = newSub
	cur.FullDomain = newFull

	resolvedIPs, err := s.validateTarget(ctx, set, cur)
	if err != nil {
		return nil, err
	}
	cur.ResolvedIPs = strings.Join(resolvedIPs, ",")

	if err := s.validateCertificateRef(cur); err != nil {
		return nil, err
	}
	cur.SyncStatus = storage.SyncPending
	if err := s.db.Save(cur).Error; err != nil {
		return nil, apperr.Internal("保存代理服务失败", err)
	}
	s.syncCert(ctx, cur)
	s.apply(ctx, "修改代理 "+cur.FullDomain)
	return s.Get(cur.ID)
}

// Delete 删除代理服务。
func (s *Service) Delete(ctx context.Context, id int64) error {
	p, err := s.Get(id)
	if err != nil {
		return err
	}
	if err := s.db.Delete(&storage.ProxyService{}, id).Error; err != nil {
		return apperr.Internal("删除代理服务失败", err)
	}
	s.apply(ctx, "删除代理 "+p.FullDomain)
	return nil
}

// SetEnabled 启用/禁用代理服务。
func (s *Service) SetEnabled(ctx context.Context, id int64, enabled bool) (*storage.ProxyService, error) {
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if p.Enabled == enabled {
		return p, nil
	}
	if err := s.db.Model(&storage.ProxyService{}).Where("id = ?", id).Updates(map[string]any{
		"enabled":     enabled,
		"sync_status": storage.SyncPending,
	}).Error; err != nil {
		return nil, apperr.Internal("更新代理状态失败", err)
	}
	reason := "禁用代理 " + p.FullDomain
	if enabled {
		reason = "启用代理 " + p.FullDomain
	}
	s.apply(ctx, reason)
	return s.Get(id)
}

// Batch 批量启用、禁用、删除。
func (s *Service) Batch(ctx context.Context, ids []int64, op string) (int, error) {
	if len(ids) == 0 {
		return 0, apperr.BadRequest("请选择要操作的代理服务")
	}
	if len(ids) > 100 {
		return 0, apperr.BadRequest("单次批量操作不能超过 100 条")
	}
	switch op {
	case "enable", "disable":
		enabled := op == "enable"
		res := s.db.Model(&storage.ProxyService{}).Where("id IN ?", ids).Updates(map[string]any{
			"enabled":     enabled,
			"sync_status": storage.SyncPending,
		})
		if res.Error != nil {
			return 0, apperr.Internal("批量更新失败", res.Error)
		}
		s.apply(ctx, "批量"+op)
		return int(res.RowsAffected), nil
	case "delete":
		res := s.db.Where("id IN ?", ids).Delete(&storage.ProxyService{})
		if res.Error != nil {
			return 0, apperr.Internal("批量删除失败", res.Error)
		}
		s.apply(ctx, "批量删除代理")
		return int(res.RowsAffected), nil
	default:
		return 0, apperr.BadRequest("不支持的批量操作")
	}
}

// TestHealth 检测上游连通性并记录结果。
func (s *Service) TestHealth(ctx context.Context, id int64) (*storage.ProxyService, error) {
	p, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	set, err := s.settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}
	ac := p.Advanced()
	timeout := time.Duration(set.ConnectTimeout) * time.Second
	latency, herr := CheckHealth(ctx, p.TargetScheme, p.TargetHost, p.TargetPort, ac.HostHeader, timeout)

	now := time.Now().UTC()
	status := storage.HealthOK
	errMsg := ""
	if herr != nil {
		status = storage.HealthFailed
		errMsg = herr.Error()
	} else {
		errMsg = fmt.Sprintf("连通正常，延迟 %d ms", latency)
	}
	if err := s.db.Model(&storage.ProxyService{}).Where("id = ?", id).Updates(map[string]any{
		"health_status":   status,
		"health_error":    truncate(errMsg, 500),
		"health_checked":  now,
	}).Error; err != nil {
		return nil, apperr.Internal("保存健康检查结果失败", err)
	}
	p.HealthStatus = status
	p.HealthError = truncate(errMsg, 500)
	p.HealthChecked = &now
	return p, nil
}

// HealthCheckAll 对已启用的代理做批量健康检查，供后台任务调用。
func (s *Service) HealthCheckAll(ctx context.Context) {
	var rows []storage.ProxyService
	if err := s.db.Where("enabled = ?", true).Find(&rows).Error; err != nil {
		return
	}
	set, err := s.settings.Get()
	if err != nil {
		return
	}
	timeout := time.Duration(set.ConnectTimeout) * time.Second
	sem := make(chan struct{}, 5)
	for i := range rows {
		p := rows[i]
		sem <- struct{}{}
		go func() {
			defer func() { <-sem }()
			ac := p.Advanced()
			_, herr := CheckHealth(ctx, p.TargetScheme, p.TargetHost, p.TargetPort, ac.HostHeader, timeout)
			now := time.Now().UTC()
			status := storage.HealthOK
			msg := ""
			if herr != nil {
				status = storage.HealthFailed
				msg = truncate(herr.Error(), 500)
			}
			_ = s.db.Model(&storage.ProxyService{}).Where("id = ?", p.ID).Updates(map[string]any{
				"health_status":  status,
				"health_error":   msg,
				"health_checked": now,
			}).Error
		}()
	}
}

// GenerateSubdomain 为前端预览生成子域名（不落库）。
func (s *Service) GenerateSubdomain(baseDomainID int64, mode, name string) (map[string]any, error) {
	set, err := s.settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}
	base, err := s.baseDomain(baseDomainID)
	if err != nil {
		return nil, err
	}
	sub, err := s.pickSubdomain(set, mode, name, "", base)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"subdomain":  sub,
		"fullDomain": domain.FullDomain(sub, base.Domain),
	}, nil
}

// Reload 触发一次配置重新加载。
func (s *Service) Reload(ctx context.Context) error {
	return s.applyErr(ctx, "手动重新加载代理配置")
}

func (s *Service) allocateAndInsert(ctx context.Context, set settings.Settings, p *storage.ProxyService, base *storage.BaseDomain, in Input) error {
	attempts := 5
	for i := 0; i < attempts; i++ {
		sub, err := s.pickSubdomain(set, in.SubdomainMode, p.Name, in.Subdomain, base)
		if err != nil {
			return err
		}
		p.Subdomain = sub
		p.FullDomain = domain.FullDomain(sub, base.Domain)

		// 由数据库唯一索引兜底，防止并发创建出重复域名。
		err = s.db.Create(p).Error
		if err == nil {
			return nil
		}
		if ErrUniqueViolation(err) {
			if in.SubdomainMode == "random" || in.SubdomainMode == "auto" || in.SubdomainMode == "" {
				p.ID = 0
				continue
			}
			return apperr.Conflict("完整域名 " + p.FullDomain + " 已被占用")
		}
		return apperr.Internal("创建代理服务失败", err)
	}
	return apperr.Conflict("多次尝试后仍未分配到可用子域名，请稍后重试")
}

func (s *Service) pickSubdomain(set settings.Settings, mode, name, manual string, base *storage.BaseDomain) (string, error) {
	if mode == "" {
		mode = "auto"
	}
	if mode == "manual" {
		if strings.TrimSpace(manual) == "" {
			return "", apperr.BadRequest("请填写子域名前缀")
		}
		sub, err := domain.ValidateSubdomain(manual)
		if err != nil {
			return "", apperr.BadRequest(err.Error())
		}
		if set.IsReserved(sub) {
			return "", apperr.Conflict("子域名 " + sub + " 属于保留名称，请更换")
		}
		if domain.FullDomain(sub, base.Domain) == base.Domain {
			return "", apperr.BadRequest("子域名不能为空")
		}
		return sub, nil
	}
	// 自动模式下如果名称无法转换或命中保留名，改用随机串。
	sub, err := domain.Allocate(mode, name, "", set.RandomSubdomainLength)
	if err != nil {
		return "", apperr.BadRequest(err.Error())
	}
	if set.IsReserved(sub) {
		if mode == "random" {
			return "", apperr.BadRequest("随机生成的子域名命中保留名称，请重试")
		}
		sub = domain.RandomSubdomain(set.RandomSubdomainLength)
	}
	if domain.FullDomain(sub, base.Domain) == base.Domain {
		sub = domain.RandomSubdomain(set.RandomSubdomainLength)
	}
	return sub, nil
}

func (s *Service) baseDomain(id int64) (*storage.BaseDomain, error) {
	if id <= 0 {
		return nil, apperr.BadRequest("请选择基础域名")
	}
	var d storage.BaseDomain
	if err := s.db.First(&d, id).Error; err != nil {
		return nil, apperr.BadRequest("基础域名不存在")
	}
	return &d, nil
}

func (s *Service) validateTarget(ctx context.Context, set settings.Settings, p *storage.ProxyService) ([]string, error) {
	policy := TargetPolicy{
		AllowPrivate:      set.AllowPrivateTargets,
		ExtraBlockedCIDRs: set.ExtraBlockedCIDRs,
		SelfPorts:         s.selfPorts,
	}
	// 收集已注册域名，阻止代理指向自身形成循环。
	var domains []string
	var baseRows []storage.BaseDomain
	if err := s.db.Find(&baseRows).Error; err == nil {
		for _, b := range baseRows {
			domains = append(domains, b.Domain)
		}
	}
	var proxyRows []struct {
		FullDomain string
	}
	if err := s.db.Model(&storage.ProxyService{}).Select("full_domain").Scan(&proxyRows).Error; err == nil {
		for _, r := range proxyRows {
			domains = append(domains, r.FullDomain)
		}
	}
	policy.RegisteredDomains = domains
	ips, _, err := ValidateTarget(ctx, policy, p.TargetScheme, p.TargetHost, p.TargetPort)
	return ips, err
}

func (s *Service) validateCertificateRef(p *storage.ProxyService) error {
	if p.CertificateID == nil {
		return nil
	}
	var c storage.Certificate
	if err := s.db.First(&c, *p.CertificateID).Error; err != nil {
		return apperr.BadRequest("指定的证书不存在")
	}
	if c.Status == storage.CertStatusExpired {
		return apperr.BadRequest("指定的证书已过期")
	}
	if !certCovers(&c, p.FullDomain) {
		return apperr.BadRequest("指定的证书不覆盖域名 " + p.FullDomain)
	}
	if p.TLSMode != storage.TLSManual {
		return apperr.BadRequest("只有手动选择证书的 HTTPS 策略才能指定证书")
	}
	return nil
}

func validateName(in string) (string, error) {
	name := strings.TrimSpace(in)
	if name == "" {
		return "", apperr.BadRequest("应用名称不能为空")
	}
	if len([]rune(name)) > 64 {
		return "", apperr.BadRequest("应用名称不能超过 64 个字符")
	}
	return name, nil
}

func validateTLSMode(mode string, certID *int64) (string, error) {
	if mode == "" {
		mode = storage.TLSInherit
	}
	switch mode {
	case storage.TLSInherit, storage.TLSOff, storage.TLSAuto, storage.TLSWildcard:
		if certID != nil && *certID > 0 && mode != storage.TLSManual {
			return "", apperr.BadRequest("只有「使用指定证书」策略才能选择证书")
		}
		return mode, nil
	case storage.TLSManual:
		if certID == nil || *certID == 0 {
			return "", apperr.BadRequest("请选择要使用的手动导入证书")
		}
		return mode, nil
	default:
		return "", apperr.BadRequest("HTTPS 策略无效")
	}
}

func (s *Service) syncCert(ctx context.Context, p *storage.ProxyService) {
	if s.certSync != nil {
		_ = s.certSync(ctx, p)
	}
}

func (s *Service) apply(ctx context.Context, reason string) {
	_ = s.applyErr(ctx, reason)
}

func (s *Service) applyErr(ctx context.Context, reason string) error {
	if s.applier == nil {
		return nil
	}
	return s.applier.Apply(ctx, reason)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
