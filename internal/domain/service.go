package domain

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"proxygate/internal/apperr"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

// Applier 由代理引擎实现，用于在配置变更后重新加载。
type Applier interface {
	Apply(ctx context.Context, reason string) error
}

// Service 基础域名服务。
type Service struct {
	db       *gorm.DB
	settings *settings.Service
	applier  Applier
}

// New 创建基础域名服务。
func New(db *gorm.DB, set *settings.Service) *Service {
	return &Service{db: db, settings: set}
}

// SetApplier 注入配置加载器。
func (s *Service) SetApplier(a Applier) { s.applier = a }

// Input 新增/修改基础域名的入参。
type Input struct {
	Domain             string `json:"domain"`
	Remark             string `json:"remark"`
	Enabled            bool   `json:"enabled"`
	DefaultTLSStrategy string `json:"defaultTlsStrategy"`
	IsDefault          bool   `json:"isDefault"`
}

// List 返回全部基础域名，附带已分配子域名数量。
func (s *Service) List() ([]storage.BaseDomain, error) {
	var rows []storage.BaseDomain
	if err := s.db.Order("is_default DESC, id ASC").Find(&rows).Error; err != nil {
		return nil, apperr.Internal("读取基础域名失败", err)
	}
	if len(rows) == 0 {
		return rows, nil
	}
	ids := make([]int64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	type countRow struct {
		BaseDomainID int64
		Total        int64
	}
	var counts []countRow
	if err := s.db.Model(&storage.ProxyService{}).
		Select("base_domain_id, count(*) as total").
		Where("base_domain_id IN ?", ids).
		Group("base_domain_id").Scan(&counts).Error; err != nil {
		return nil, apperr.Internal("统计子域名数量失败", err)
	}
	idx := map[int64]int64{}
	for _, c := range counts {
		idx[c.BaseDomainID] = c.Total
	}
	for i := range rows {
		rows[i].ProxyCount = idx[rows[i].ID]
	}
	return rows, nil
}

// Get 读取单个基础域名。
func (s *Service) Get(id int64) (*storage.BaseDomain, error) {
	var d storage.BaseDomain
	if err := s.db.First(&d, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperr.NotFound("基础域名不存在")
		}
		return nil, apperr.Internal("读取基础域名失败", err)
	}
	return &d, nil
}

// Create 新增基础域名。
func (s *Service) Create(ctx context.Context, in Input) (*storage.BaseDomain, error) {
	d, err := ValidateBaseDomain(in.Domain)
	if err != nil {
		return nil, apperr.BadRequest(err.Error())
	}
	var exist int64
	if err := s.db.Model(&storage.BaseDomain{}).Where("domain = ?", d).Count(&exist).Error; err != nil {
		return nil, apperr.Internal("检查域名是否重复失败", err)
	}
	if exist > 0 {
		return nil, apperr.Conflict("该基础域名已存在")
	}
	strategy, err := normalizeStrategy(in.DefaultTLSStrategy)
	if err != nil {
		return nil, err
	}
	var total int64
	if err := s.db.Model(&storage.BaseDomain{}).Count(&total).Error; err != nil {
		return nil, apperr.Internal("统计基础域名失败", err)
	}
	row := &storage.BaseDomain{
		Domain:             d,
		Remark:             strings.TrimSpace(in.Remark),
		Enabled:            in.Enabled,
		DefaultTLSStrategy: strategy,
		DNSStatus:          storage.DNSUnknown,
		IsDefault:          in.IsDefault || total == 0,
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if row.IsDefault {
			if err := tx.Model(&storage.BaseDomain{}).Where("is_default = ?", true).Update("is_default", false).Error; err != nil {
				return err
			}
		}
		return tx.Create(row).Error
	}); err != nil {
		return nil, apperr.Internal("创建基础域名失败", err)
	}
	if row.IsDefault {
		s.syncDefaultSetting(row.ID)
	}
	s.apply(ctx, "新增基础域名 "+row.Domain)
	return row, nil
}

// Update 修改基础域名。
func (s *Service) Update(ctx context.Context, id int64, in Input) (*storage.BaseDomain, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	d, verr := ValidateBaseDomain(in.Domain)
	if verr != nil {
		return nil, apperr.BadRequest(verr.Error())
	}
	if d != row.Domain {
		var used int64
		if err := s.db.Model(&storage.ProxyService{}).Where("base_domain_id = ?", id).Count(&used).Error; err != nil {
			return nil, apperr.Internal("检查关联代理失败", err)
		}
		if used > 0 {
			return nil, apperr.Conflict("该基础域名下已分配子域名，不能修改域名本身")
		}
		var dup int64
		if err := s.db.Model(&storage.BaseDomain{}).Where("domain = ? AND id <> ?", d, id).Count(&dup).Error; err != nil {
			return nil, apperr.Internal("检查域名是否重复失败", err)
		}
		if dup > 0 {
			return nil, apperr.Conflict("该基础域名已存在")
		}
	}
	strategy, err := normalizeStrategy(in.DefaultTLSStrategy)
	if err != nil {
		return nil, err
	}
	row.Domain = d
	row.Remark = strings.TrimSpace(in.Remark)
	row.Enabled = in.Enabled
	row.DefaultTLSStrategy = strategy
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if in.IsDefault && !row.IsDefault {
			if err := tx.Model(&storage.BaseDomain{}).Where("is_default = ?", true).Update("is_default", false).Error; err != nil {
				return err
			}
			row.IsDefault = true
		}
		return tx.Save(row).Error
	}); err != nil {
		return nil, apperr.Internal("保存基础域名失败", err)
	}
	if row.IsDefault {
		s.syncDefaultSetting(row.ID)
	}
	s.apply(ctx, "修改基础域名 "+row.Domain)
	return row, nil
}

// Delete 删除基础域名，删除前检查关联的代理与证书。
func (s *Service) Delete(ctx context.Context, id int64) error {
	row, err := s.Get(id)
	if err != nil {
		return err
	}
	var proxies []storage.ProxyService
	if err := s.db.Where("base_domain_id = ?", id).Limit(5).Find(&proxies).Error; err != nil {
		return apperr.Internal("检查关联代理失败", err)
	}
	if len(proxies) > 0 {
		names := make([]string, 0, len(proxies))
		for _, p := range proxies {
			names = append(names, p.FullDomain)
		}
		return apperr.Conflict(fmt.Sprintf("该基础域名下仍有代理服务（%s 等），请先删除或迁移", strings.Join(names, "、")))
	}
	var certCount int64
	if err := s.db.Model(&storage.Certificate{}).Where("base_domain_id = ?", id).Count(&certCount).Error; err != nil {
		return apperr.Internal("检查关联证书失败", err)
	}
	if certCount > 0 {
		return apperr.Conflict("该基础域名仍有关联的泛域名证书，请先在证书管理中处理")
	}
	if err := s.db.Delete(&storage.BaseDomain{}, id).Error; err != nil {
		return apperr.Internal("删除基础域名失败", err)
	}
	if row.IsDefault {
		var next storage.BaseDomain
		if err := s.db.Order("id ASC").First(&next).Error; err == nil {
			_ = s.db.Model(&next).Update("is_default", true).Error
			s.syncDefaultSetting(next.ID)
		} else {
			s.syncDefaultSetting(0)
		}
	}
	s.apply(ctx, "删除基础域名 "+row.Domain)
	return nil
}

// SetDefault 设置默认基础域名。
func (s *Service) SetDefault(ctx context.Context, id int64) error {
	if _, err := s.Get(id); err != nil {
		return err
	}
	if err := s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&storage.BaseDomain{}).Where("is_default = ?", true).Update("is_default", false).Error; err != nil {
			return err
		}
		return tx.Model(&storage.BaseDomain{}).Where("id = ?", id).Update("is_default", true).Error
	}); err != nil {
		return apperr.Internal("设置默认基础域名失败", err)
	}
	s.syncDefaultSetting(id)
	s.apply(ctx, "设置默认基础域名")
	return nil
}

// DefaultID 返回默认基础域名 ID（0 表示未配置）。
func (s *Service) DefaultID() int64 {
	if set, err := s.settings.Get(); err == nil && set.DefaultBaseDomainID > 0 {
		var count int64
		if err := s.db.Model(&storage.BaseDomain{}).Where("id = ?", set.DefaultBaseDomainID).Count(&count).Error; err == nil && count > 0 {
			return set.DefaultBaseDomainID
		}
	}
	var row storage.BaseDomain
	if err := s.db.Where("is_default = ?", true).First(&row).Error; err == nil {
		return row.ID
	}
	if err := s.db.Order("id ASC").First(&row).Error; err == nil {
		return row.ID
	}
	return 0
}

// 公共递归 DNS，用于辅助判断泛域名解析是否生效。
var checkResolvers = []string{"1.1.1.1:53", "8.8.8.8:53", "223.5.5.5:53"}

// Check 检测随机测试子域名的解析情况。
//
// 仅作辅助判断：受递归 DNS 缓存影响，不能据此断言全球解析状态。
func (s *Service) Check(ctx context.Context, id int64) (*storage.BaseDomain, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	testHost := RandomSubdomain(10) + "." + row.Domain

	results := make([]resolveResult, 0, len(checkResolvers))
	for _, server := range checkResolvers {
		results = append(results, resolveVia(ctx, server, testHost))
	}

	localIPs := localAddresses()
	status, detail := summarize(results, localIPs, testHost, row.Domain)
	now := time.Now().UTC()
	row.DNSStatus = status
	row.DNSDetail = detail
	row.DNSCheckedAt = &now
	if err := s.db.Model(row).Select("dns_status", "dns_detail", "dns_checked_at").Updates(row).Error; err != nil {
		return nil, apperr.Internal("保存 DNS 检测结果失败", err)
	}
	return row, nil
}

type resolveResult struct {
	Server   string
	IPs      []string
	NotFound bool
	Err      error
}

func resolveVia(ctx context.Context, server, host string) resolveResult {
	res := resolveResult{Server: server}
	r := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			d := net.Dialer{Timeout: 4 * time.Second}
			return d.DialContext(ctx, network, server)
		},
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := r.LookupHost(lookupCtx, host)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			res.NotFound = true
			return res
		}
		res.Err = err
		return res
	}
	sort.Strings(ips)
	res.IPs = ips
	return res
}

func summarize(results []resolveResult, localIPs []string, testHost, baseDomain string) (string, string) {
	var okCount, notFound, failed int
	ipSets := map[string]int{}
	var lastErr error
	for _, r := range results {
		switch {
		case r.Err != nil:
			failed++
			lastErr = r.Err
		case r.NotFound:
			notFound++
		default:
			okCount++
			ipSets[strings.Join(r.IPs, ",")]++
		}
	}
	switch {
	case okCount == 0 && failed == 0:
		return storage.DNSMismatch, fmt.Sprintf("泛域名解析未生效：测试子域 %s 在公共 DNS 中不存在。请确认已添加 *.%s 的 A 记录。", testHost, baseDomain)
	case okCount == 0 && failed > 0:
		msg := "DNS 检测请求失败，请检查服务器出网 DNS 是否可用"
		if lastErr != nil {
			msg += "：" + truncate(lastErr.Error(), 160)
		}
		return storage.DNSError, msg
	case okCount < len(results):
		return storage.DNSMismatch, fmt.Sprintf("解析结果不一致（%d/%d 个公共 DNS 返回结果，%d 个未返回），可能仍在生效中，请稍后再试。", okCount, len(results), notFound+failed)
	case len(ipSets) > 1:
		return storage.DNSMismatch, "不同公共 DNS 返回的解析结果不一致，可能存在解析冲突或尚未完成传播。"
	}

	var ips []string
	for set := range ipSets {
		ips = strings.Split(set, ",")
	}
	detail := "测试子域 " + testHost + " 解析到 " + strings.Join(ips, "、")
	if matched := intersect(ips, localIPs); len(matched) > 0 {
		detail += "；包含本机地址 " + strings.Join(matched, "、")
	} else {
		detail += "；未包含本机地址，若服务器有独立公网 IP，请确认解析指向正确"
	}
	return storage.DNSOK, detail
}

func intersect(a, b []string) []string {
	set := map[string]bool{}
	for _, v := range b {
		set[v] = true
	}
	out := []string{}
	for _, v := range a {
		if set[v] {
			out = append(out, v)
		}
	}
	return out
}

func localAddresses() []string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	out := []string{}
	for _, a := range addrs {
		if ipNet, ok := a.(*net.IPNet); ok && !ipNet.IP.IsLoopback() {
			out = append(out, ipNet.IP.String())
		}
	}
	return out
}

func normalizeStrategy(v string) (string, error) {
	switch v {
	case storage.TLSOff, storage.TLSAuto, storage.TLSWildcard:
		return v, nil
	case "", storage.TLSInherit:
		return storage.TLSAuto, nil
	default:
		return "", apperr.BadRequest("默认 HTTPS 策略无效")
	}
}

func (s *Service) syncDefaultSetting(id int64) {
	cur, err := s.settings.Get()
	if err != nil {
		return
	}
	if cur.DefaultBaseDomainID == id {
		return
	}
	cur.DefaultBaseDomainID = id
	_ = s.settings.Save(cur)
}

func (s *Service) apply(ctx context.Context, reason string) {
	if s.applier == nil {
		return
	}
	_ = s.applier.Apply(ctx, reason)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
