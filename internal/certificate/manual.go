package certificate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"proxygate/internal/acmeclient"
	"proxygate/internal/apperr"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

// 手动 DNS-01 等待上限：超过该时间未确认即失败，避免长期占用流程。
const manualWaitTimeout = 30 * time.Minute

type manualSession struct {
	solver *acmeclient.ManualSolver
	cancel context.CancelFunc
}

// 手动验证会话注册表（进程内），用于「我已添加记录」时放行验证。
var manualRegistry = struct {
	sync.Mutex
	m map[int64]*manualSession
}{m: map[int64]*manualSession{}}

func registerManual(id int64, sess *manualSession) {
	manualRegistry.Lock()
	defer manualRegistry.Unlock()
	manualRegistry.m[id] = sess
}

func unregisterManual(id int64) {
	manualRegistry.Lock()
	defer manualRegistry.Unlock()
	delete(manualRegistry.m, id)
}

func lookupManual(id int64) *manualSession {
	manualRegistry.Lock()
	defer manualRegistry.Unlock()
	return manualRegistry.m[id]
}

// acmeDirectory 根据设置推导 ACME 目录地址。
func acmeDirectory(set settings.Settings) string {
	if set.ACMEStaging {
		return "https://acme-staging-v02.api.letsencrypt.org/directory"
	}
	if set.ACMEProvider == "zerossl" {
		return "https://acme.zerossl.com/v2/DV90"
	}
	return "https://acme-v02.api.letsencrypt.org/directory"
}

// newIssuer 为当前设置创建签发器；账户密钥按目录地址区分，避免测试/生产账户混用。
func (s *Service) newIssuer(set settings.Settings) *acmeclient.Issuer {
	dir := acmeDirectory(set)
	sum := sha256.Sum256([]byte(dir))
	keyPath := filepath.Join(s.opts.SecretsDir, "acme-account-"+hex.EncodeToString(sum[:4])+".key")
	return acmeclient.New(acmeclient.Config{
		Directory:      dir,
		Email:          set.ACMEEmail,
		AccountKeyPath: keyPath,
		Logger:         slog.Default(),
		UserAgent:      "ProxyGate",
	})
}

// startManualIssuance 异步执行手动 DNS-01 签发流程。
func (s *Service) startManualIssuance(id int64, domain string, set settings.Settings, keepOnFailure bool) {
	ctx, cancel := context.WithTimeout(context.Background(), manualWaitTimeout+15*time.Minute)
	issuer := s.newIssuer(set)

	solver := acmeclient.NewManualSolver(func(name, value string) {
		until := time.Now().UTC().Add(manualWaitTimeout)
		_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
			"status":           storage.CertStatusAwaitingDNS,
			"dns_record_name":  name,
			"dns_record_value": value,
			"await_until":      until,
			"last_error":       "",
		}).Error
		slog.Info("已生成待添加的 DNS 记录", "domain", domain, "name", name)
	}, manualWaitTimeout)

	registerManual(id, &manualSession{solver: solver, cancel: cancel})

	go func() {
		defer unregisterManual(id)
		defer cancel()

		certPEM, keyPEM, err := issuer.Obtain(ctx, domain, solver)
		if err != nil {
			slog.Warn("手动 DNS 验证签发失败", "domain", domain, "error", err, "keepOnFailure", keepOnFailure)
			updates := map[string]any{
				"status":     storage.CertStatusFailed,
				"last_error": truncate(err.Error(), 1000),
			}
			if keepOnFailure {
				// 续期失败：旧证书仍然有效，回滚状态并保留错误信息，避免影响在用的代理。
				status := storage.CertStatusIssued
				var cur storage.Certificate
				if err := s.opts.DB.Select("not_after").First(&cur, id).Error; err == nil {
					if cur.NotAfter != nil && time.Now().After(*cur.NotAfter) {
						status = storage.CertStatusExpired
					}
				}
				updates["status"] = status
				updates["last_error"] = truncate("续期失败，旧证书继续使用："+err.Error(), 1000)
			}
			_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(updates).Error
			if keepOnFailure {
				s.apply(context.Background(), "续期失败回滚 "+domain)
			}
			return
		}

		parsed, err := ParsePEM(certPEM, keyPEM)
		if err != nil {
			_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
				"status":     storage.CertStatusFailed,
				"last_error": truncate("证书解析失败: "+err.Error(), 1000),
			}).Error
			return
		}
		paths, err := s.writeFiles(id, parsed)
		if err != nil {
			_ = s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
				"status":     storage.CertStatusFailed,
				"last_error": truncate("保存证书文件失败: "+err.Error(), 1000),
			}).Error
			return
		}

		sanRow := &storage.Certificate{}
		sanRow.SetSANList(parsed.SANs)
		now := time.Now().UTC()
		if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
			"status":        storage.CertStatusIssued,
			"issuer":        parsed.Issuer,
			"serial":        parsed.Serial,
			"not_before":    parsed.NotBefore,
			"not_after":     parsed.NotAfter,
			"fingerprint":   parsed.Fingerprint,
			"san_domains":   sanRow.SANDomains,
			"cert_path":     paths.cert,
			"key_path":      paths.key,
			"issued_at":     now,
			"last_error":    "",
			"await_until":   nil,
			"dns_record_value": "",
		}).Error; err != nil {
			slog.Warn("更新证书记录失败", "error", err)
		}
		slog.Info("手动 DNS 验证签发成功", "domain", domain, "notAfter", parsed.NotAfter)
		s.apply(context.Background(), "签发证书 "+domain)
	}()
}

// ConfirmDNS 用户确认已添加 TXT 记录，放行 ACME 验证。
func (s *Service) ConfirmDNS(ctx context.Context, id int64) (*storage.Certificate, error) {
	c, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if c.ChallengeMode != "manual" {
		return nil, apperr.BadRequest("该证书不是手动 DNS 验证方式")
	}
	sess := lookupManual(id)
	if sess == nil {
		return nil, apperr.Conflict("没有等待中的验证流程（可能已超时或服务重启过），请重新发起申请")
	}
	if !sess.solver.Presented() {
		return nil, apperr.Conflict("TXT 记录尚未生成，请稍候几秒再试")
	}
	if name, value := sess.solver.Record(); name != "" {
		if ok, detail := checkTXTVisible(ctx, name, value); !ok {
			return nil, apperr.Conflict(detail)
		}
	}
	if !sess.solver.Confirm() {
		return nil, apperr.Conflict("该验证流程已经确认过了，请等待签发结果")
	}
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).
		Updates(map[string]any{"status": storage.CertStatusIssuing}).Error; err != nil {
		return nil, apperr.Internal("更新证书状态失败", err)
	}
	slog.Info("用户已确认 DNS 记录，开始验证", "id", id, "domain", c.PrimaryDomain)
	return s.Get(id)
}

// failStaleManual 启动时把中断的手动流程标记为失败（进程内会话无法恢复）。
func (s *Service) failStaleManual() {
	res := s.opts.DB.Model(&storage.Certificate{}).
		Where("challenge_mode = ? AND status IN ?", "manual",
			[]string{storage.CertStatusAwaitingDNS, storage.CertStatusIssuing, storage.CertStatusPending}).
		Updates(map[string]any{
			"status":     storage.CertStatusFailed,
			"last_error": "服务重启中断了手动验证流程，请重新发起申请",
		})
	if res.Error == nil && res.RowsAffected > 0 {
		slog.Info("已清理中断的手动验证流程", "count", res.RowsAffected)
	}
}

// requestManual 登记一个手动 DNS-01 申请，并启动验证流程。
func (s *Service) requestManual(ctx context.Context, in RequestInput, typ string) (*storage.Certificate, error) {
	set, err := s.opts.Settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}

	var domain string
	var baseID *int64
	switch typ {
	case storage.CertWildcard:
		if in.BaseDomainID <= 0 {
			return nil, apperr.BadRequest("泛域名证书需要选择基础域名")
		}
		var base storage.BaseDomain
		if err := s.opts.DB.First(&base, in.BaseDomainID).Error; err != nil {
			return nil, apperr.BadRequest("基础域名不存在")
		}
		domain = "*." + base.Domain
		baseID = &base.ID
	case storage.CertACME:
		host := normalizeHost(in.Domain)
		if host == "" {
			return nil, apperr.BadRequest("请填写要申请证书的域名")
		}
		var p storage.ProxyService
		if err := s.opts.DB.Where("full_domain = ?", host).First(&p).Error; err != nil {
			return nil, apperr.BadRequest("该域名尚未注册为代理服务，只有已注册的域名才能申请证书")
		}
		if !p.Enabled {
			return nil, apperr.BadRequest("代理服务已禁用，启用后才能申请证书")
		}
		if p.TLSMode == storage.TLSOff {
			return nil, apperr.BadRequest("该代理的 HTTPS 策略为「关闭」，请先调整")
		}
		domain = host
	default:
		return nil, apperr.BadRequest("证书类型无效")
	}

	var exist storage.Certificate
	if err := s.opts.DB.Where("type = ? AND primary_domain = ?", typ, domain).First(&exist).Error; err == nil {
		switch exist.Status {
		case storage.CertStatusIssued:
			return nil, apperr.Conflict("该域名的证书已存在且已签发")
		case storage.CertStatusAwaitingDNS, storage.CertStatusIssuing, storage.CertStatusPending:
			return nil, apperr.Conflict("该域名已有进行中的申请，请在证书列表继续完成验证或重试")
		}
	}

	now := time.Now().UTC()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = domain
	}
	row := &storage.Certificate{
		Name:          name,
		Type:          typ,
		PrimaryDomain: domain,
		Status:        storage.CertStatusPending,
		AutoRenew:     false,
		ChallengeMode: "manual",
		BaseDomainID:  baseID,
		RequestedAt:   &now,
		Remark:        strings.TrimSpace(in.Remark),
	}
	row.SetSANList([]string{domain})
	if err := s.opts.DB.Create(row).Error; err != nil {
		return nil, apperr.Internal("创建证书记录失败", err)
	}

	s.startManualIssuance(row.ID, domain, set, false)
	return s.Get(row.ID)
}

func normalizeHost(in string) string {
	h := strings.ToLower(strings.TrimSpace(in))
	h = strings.TrimSuffix(h, ".")
	return h
}


// Renew 手动续期「手动 DNS 验证」方式的证书。
//
// 续期期间旧证书继续对外服务，只有新证书签发成功后才替换文件；
// 失败时回滚状态并保留错误信息，不影响在用代理。
func (s *Service) Renew(ctx context.Context, id int64) (*storage.Certificate, error) {
	c, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if c.ChallengeMode != "manual" {
		return nil, apperr.BadRequest("自动签发的证书由代理引擎自动续期，手动导入的证书请使用「替换」")
	}
	if lookupManual(id) != nil {
		return nil, apperr.Conflict("该证书已有进行中的验证流程，请先完成验证")
	}
	set, err := s.opts.Settings.Get()
	if err != nil {
		return nil, apperr.Internal("读取系统设置失败", err)
	}
	now := time.Now().UTC()
	if err := s.opts.DB.Model(&storage.Certificate{}).Where("id = ?", id).Updates(map[string]any{
		"status":           storage.CertStatusRenewing,
		"last_error":       "",
		"requested_at":     now,
		"dns_record_name":  "",
		"dns_record_value": "",
		"await_until":      nil,
	}).Error; err != nil {
		return nil, apperr.Internal("更新证书状态失败", err)
	}
	slog.Info("开始手动续期", "id", id, "domain", c.PrimaryDomain)
	s.startManualIssuance(id, c.PrimaryDomain, set, true)
	return s.Get(id)
}


// txtResolvers 用于确认前探测 TXT 是否已可见的公共解析器。
var txtResolvers = []string{"1.1.1.1:53", "8.8.8.8:53", "223.5.5.5:53"}

// checkTXTVisible 判断待添加的 TXT 记录是否已被公共 DNS 解析到。
//
// 目的是在触发 CA 校验前拦住「记录还没生效 / 写错位置」的情况，
// 避免白白消耗一次失败的授权校验（失败次数会计入 CA 的频率限制）。
func checkTXTVisible(ctx context.Context, name, value string) (bool, string) {
	var lastErr string
	for _, server := range txtResolvers {
		r := &net.Resolver{
			PreferGo: true,
			Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
				d := net.Dialer{Timeout: 3 * time.Second}
				return d.DialContext(ctx, network, server)
			},
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		vals, err := r.LookupTXT(lookupCtx, name)
		cancel()
		if err != nil {
			lastErr = err.Error()
			continue
		}
		for _, v := range vals {
			if strings.TrimSpace(v) == value {
				return true, ""
			}
		}
		lastErr = "解析结果中没有匹配的 TXT 值"
	}
	return false, fmt.Sprintf(
		"公共 DNS 尚查不到 %s 的正确 TXT 记录（%s）。请确认主机记录没有多写或漏写域名后缀，"+
			"例如区域为 r.nxsir.cn 时主机记录应填 _acme-challenge 而不是完整域名；等待 1-2 分钟后再点「验证」。",
		name, lastErr)
}
