// Package settings 管理可在 Web 面板中修改的系统设置。
package settings

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"gorm.io/gorm"

	"proxygate/internal/storage"
)

// 设置项 key。
const (
	KeySystemName              = "systemName"
	KeyDefaultBaseDomainID     = "defaultBaseDomainId"
	KeyRandomSubdomainLength   = "randomSubdomainLength"
	KeyReservedSubdomains      = "reservedSubdomains"
	KeyConnectTimeout          = "defaultConnectTimeout"
	KeyResponseHeaderTimeout   = "defaultResponseHeaderTimeout"
	KeyLogRetentionDays        = "logRetentionDays"
	KeyDefaultTLSStrategy      = "defaultTlsStrategy"
	KeyACMEProvider            = "acmeProvider"
	KeyACMEEmail               = "acmeEmail"
	KeyACMEStaging             = "acmeStaging"
	KeyDefaultDNSProviderID    = "defaultDnsProviderId"
	KeyCertExpiryWarningDays   = "certExpiryWarningDays"
	KeyHTTPRedirectDefault     = "httpRedirectDefault"
	KeyHealthCheckInterval     = "healthCheckInterval"
	KeyAllowPrivateTargets     = "allowPrivateTargets"
	KeyExtraBlockedCIDRs       = "extraBlockedCidrs"
)

// 默认保留子域名，避免占用常见服务名与管理面板域名。
var defaultReserved = []string{
	"www", "api", "admin", "administrator", "root", "mail", "smtp", "imap", "pop",
	"ftp", "sftp", "ssh", "git", "gitlab", "jenkins", "ci", "cd", "db", "database",
	"mysql", "postgres", "redis", "mongo", "ns", "ns1", "ns2", "dns", "vpn", "proxy",
	"panel", "manage", "status", "monitor", "grafana", "prometheus", "test", "dev",
	"staging", "demo", "static", "cdn", "assets", "img", "download", "upload",
}

// Settings 系统设置。
type Settings struct {
	SystemName              string   `json:"systemName"`
	DefaultBaseDomainID     int64    `json:"defaultBaseDomainId"`
	RandomSubdomainLength   int      `json:"randomSubdomainLength"`
	ReservedSubdomains      []string `json:"reservedSubdomains"`
	ConnectTimeout          int      `json:"defaultConnectTimeout"`
	ResponseHeaderTimeout   int      `json:"defaultResponseHeaderTimeout"`
	LogRetentionDays        int      `json:"logRetentionDays"`
	DefaultTLSStrategy      string   `json:"defaultTlsStrategy"`
	ACMEProvider            string   `json:"acmeProvider"`
	ACMEEmail               string   `json:"acmeEmail"`
	ACMEStaging             bool     `json:"acmeStaging"`
	DefaultDNSProviderID    int64    `json:"defaultDnsProviderId"`
	CertExpiryWarningDays   int      `json:"certExpiryWarningDays"`
	HTTPRedirectDefault     bool     `json:"httpRedirectDefault"`
	HealthCheckInterval     int      `json:"healthCheckInterval"`
	AllowPrivateTargets     bool     `json:"allowPrivateTargets"`
	ExtraBlockedCIDRs       []string `json:"extraBlockedCidrs"`
}

// Default 返回默认设置。
func Default() Settings {
	return Settings{
		SystemName:            "ProxyGate",
		RandomSubdomainLength: 8,
		ReservedSubdomains:    append([]string{}, defaultReserved...),
		ConnectTimeout:        5,
		ResponseHeaderTimeout: 30,
		LogRetentionDays:      30,
		DefaultTLSStrategy:    storage.TLSAuto,
		ACMEProvider:          "letsencrypt",
		ACMEStaging:           false,
		CertExpiryWarningDays: 30,
		HTTPRedirectDefault:   true,
		HealthCheckInterval:   60,
		AllowPrivateTargets:   true,
		ExtraBlockedCIDRs:     []string{},
	}
}

// Service 设置服务。
type Service struct {
	db *gorm.DB
}

// New 创建设置服务。
func New(db *gorm.DB) *Service { return &Service{db: db} }

// Get 读取设置，缺失项使用默认值。
func (s *Service) Get() (Settings, error) {
	out := Default()
	var rows []storage.SystemSetting
	if err := s.db.Find(&rows).Error; err != nil {
		return out, fmt.Errorf("读取系统设置失败: %w", err)
	}
	for _, r := range rows {
		if err := apply(&out, r.Key, r.Value); err != nil {
			return out, fmt.Errorf("设置项 %s 解析失败: %w", r.Key, err)
		}
	}
	return out, nil
}

// Save 校验并保存设置，只写入发生变化的项。
func (s *Service) Save(in Settings) error {
	if err := Validate(&in); err != nil {
		return err
	}
	cur, err := s.Get()
	if err != nil {
		return err
	}
	pairs, err := diff(cur, in)
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for k, v := range pairs {
			row := storage.SystemSetting{Key: k, Value: v, UpdatedAt: time.Now().UTC()}
			if err := tx.Save(&row).Error; err != nil {
				return fmt.Errorf("保存设置项 %s 失败: %w", k, err)
			}
		}
		return nil
	})
}

// Validate 校验设置取值范围。
func Validate(s *Settings) error {
	s.SystemName = strings.TrimSpace(s.SystemName)
	if s.SystemName == "" {
		s.SystemName = "ProxyGate"
	}
	if len([]rune(s.SystemName)) > 32 {
		return fmt.Errorf("系统名称不能超过 32 个字符")
	}
	if s.RandomSubdomainLength < 4 || s.RandomSubdomainLength > 32 {
		return fmt.Errorf("随机子域名长度需在 4-32 之间")
	}
	if s.ConnectTimeout < 1 || s.ConnectTimeout > 300 {
		return fmt.Errorf("连接超时需在 1-300 秒之间")
	}
	if s.ResponseHeaderTimeout < 1 || s.ResponseHeaderTimeout > 600 {
		return fmt.Errorf("响应头超时需在 1-600 秒之间")
	}
	if s.LogRetentionDays < 1 || s.LogRetentionDays > 3650 {
		return fmt.Errorf("日志保留天数需在 1-3650 之间")
	}
	if s.CertExpiryWarningDays < 1 || s.CertExpiryWarningDays > 365 {
		return fmt.Errorf("证书过期提醒天数需在 1-365 之间")
	}
	if s.HealthCheckInterval < 15 || s.HealthCheckInterval > 3600 {
		return fmt.Errorf("健康检查间隔需在 15-3600 秒之间")
	}
	switch s.DefaultTLSStrategy {
	case storage.TLSOff, storage.TLSAuto, storage.TLSWildcard:
	default:
		return fmt.Errorf("默认 HTTPS 策略无效")
	}
	switch s.ACMEProvider {
	case "letsencrypt", "zerossl":
	default:
		return fmt.Errorf("ACME 服务商无效")
	}
	if s.ACMEEmail != "" {
		if _, err := mail.ParseAddress(s.ACMEEmail); err != nil {
			return fmt.Errorf("ACME 联系邮箱格式无效")
		}
	}
	cleaned := make([]string, 0, len(s.ReservedSubdomains))
	seen := map[string]bool{}
	for _, r := range s.ReservedSubdomains {
		r = strings.ToLower(strings.TrimSpace(r))
		if r == "" || seen[r] {
			continue
		}
		seen[r] = true
		cleaned = append(cleaned, r)
	}
	s.ReservedSubdomains = cleaned
	if s.ExtraBlockedCIDRs == nil {
		s.ExtraBlockedCIDRs = []string{}
	}
	return nil
}

// IsReserved 判断子域名是否被保留。
func (s *Settings) IsReserved(sub string) bool {
	sub = strings.ToLower(sub)
	for _, r := range s.ReservedSubdomains {
		if r == sub {
			return true
		}
	}
	return false
}

func apply(s *Settings, key, raw string) error {
	switch key {
	case KeySystemName:
		return json.Unmarshal([]byte(raw), &s.SystemName)
	case KeyDefaultBaseDomainID:
		return json.Unmarshal([]byte(raw), &s.DefaultBaseDomainID)
	case KeyRandomSubdomainLength:
		return json.Unmarshal([]byte(raw), &s.RandomSubdomainLength)
	case KeyReservedSubdomains:
		return json.Unmarshal([]byte(raw), &s.ReservedSubdomains)
	case KeyConnectTimeout:
		return json.Unmarshal([]byte(raw), &s.ConnectTimeout)
	case KeyResponseHeaderTimeout:
		return json.Unmarshal([]byte(raw), &s.ResponseHeaderTimeout)
	case KeyLogRetentionDays:
		return json.Unmarshal([]byte(raw), &s.LogRetentionDays)
	case KeyDefaultTLSStrategy:
		return json.Unmarshal([]byte(raw), &s.DefaultTLSStrategy)
	case KeyACMEProvider:
		return json.Unmarshal([]byte(raw), &s.ACMEProvider)
	case KeyACMEEmail:
		return json.Unmarshal([]byte(raw), &s.ACMEEmail)
	case KeyACMEStaging:
		return json.Unmarshal([]byte(raw), &s.ACMEStaging)
	case KeyDefaultDNSProviderID:
		return json.Unmarshal([]byte(raw), &s.DefaultDNSProviderID)
	case KeyCertExpiryWarningDays:
		return json.Unmarshal([]byte(raw), &s.CertExpiryWarningDays)
	case KeyHTTPRedirectDefault:
		return json.Unmarshal([]byte(raw), &s.HTTPRedirectDefault)
	case KeyHealthCheckInterval:
		return json.Unmarshal([]byte(raw), &s.HealthCheckInterval)
	case KeyAllowPrivateTargets:
		return json.Unmarshal([]byte(raw), &s.AllowPrivateTargets)
	case KeyExtraBlockedCIDRs:
		return json.Unmarshal([]byte(raw), &s.ExtraBlockedCIDRs)
	default:
		// 未知键忽略，保持向前兼容。
		return nil
	}
}

func diff(cur, in Settings) (map[string]string, error) {
	out := map[string]string{}
	pairs := map[string]any{
		KeySystemName:            in.SystemName,
		KeyDefaultBaseDomainID:   in.DefaultBaseDomainID,
		KeyRandomSubdomainLength: in.RandomSubdomainLength,
		KeyReservedSubdomains:    in.ReservedSubdomains,
		KeyConnectTimeout:        in.ConnectTimeout,
		KeyResponseHeaderTimeout: in.ResponseHeaderTimeout,
		KeyLogRetentionDays:      in.LogRetentionDays,
		KeyDefaultTLSStrategy:    in.DefaultTLSStrategy,
		KeyACMEProvider:          in.ACMEProvider,
		KeyACMEEmail:             in.ACMEEmail,
		KeyACMEStaging:           in.ACMEStaging,
		KeyDefaultDNSProviderID:  in.DefaultDNSProviderID,
		KeyCertExpiryWarningDays: in.CertExpiryWarningDays,
		KeyHTTPRedirectDefault:   in.HTTPRedirectDefault,
		KeyHealthCheckInterval:   in.HealthCheckInterval,
		KeyAllowPrivateTargets:   in.AllowPrivateTargets,
		KeyExtraBlockedCIDRs:     in.ExtraBlockedCIDRs,
	}
	curPairs := map[string]any{
		KeySystemName:            cur.SystemName,
		KeyDefaultBaseDomainID:   cur.DefaultBaseDomainID,
		KeyRandomSubdomainLength: cur.RandomSubdomainLength,
		KeyReservedSubdomains:    cur.ReservedSubdomains,
		KeyConnectTimeout:        cur.ConnectTimeout,
		KeyResponseHeaderTimeout: cur.ResponseHeaderTimeout,
		KeyLogRetentionDays:      cur.LogRetentionDays,
		KeyDefaultTLSStrategy:    cur.DefaultTLSStrategy,
		KeyACMEProvider:          cur.ACMEProvider,
		KeyACMEEmail:             cur.ACMEEmail,
		KeyACMEStaging:           cur.ACMEStaging,
		KeyDefaultDNSProviderID:  cur.DefaultDNSProviderID,
		KeyCertExpiryWarningDays: cur.CertExpiryWarningDays,
		KeyHTTPRedirectDefault:   cur.HTTPRedirectDefault,
		KeyHealthCheckInterval:   cur.HealthCheckInterval,
		KeyAllowPrivateTargets:   cur.AllowPrivateTargets,
		KeyExtraBlockedCIDRs:     cur.ExtraBlockedCIDRs,
	}
	for k, v := range pairs {
		a, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		b, err := json.Marshal(curPairs[k])
		if err != nil {
			return nil, err
		}
		if string(a) != string(b) {
			out[k] = string(a)
		}
	}
	return out, nil
}
