// Package storage 定义数据库模型与访问层。
//
// SQLite 是全部业务配置的唯一事实来源；Caddy 的证书存储独立于数据库，
// 数据库中只保留证书的业务元数据与引用关系。
package storage

import (
	"time"
)

// 代理同步状态。
const (
	SyncPending = "pending"
	SyncApplied = "applied"
	SyncFailed  = "failed"
)

// 上游健康状态。
const (
	HealthUnknown = "unknown"
	HealthOK      = "ok"
	HealthFailed  = "failed"
)

// HTTPS 策略。
const (
	TLSInherit  = "inherit"
	TLSOff      = "off"
	TLSAuto     = "auto"
	TLSWildcard = "wildcard"
	TLSManual   = "manual"
)

// 证书类型。
const (
	CertACME     = "acme_single"
	CertWildcard = "acme_wildcard"
	CertManual   = "manual"
)

// 证书状态。
const (
	CertStatusDisabled = "disabled"
	CertStatusPending  = "pending"
	CertStatusIssuing  = "issuing"
	CertStatusIssued   = "issued"
	CertStatusRenewing = "renewing"
	CertStatusFailed   = "failed"
	CertStatusExpired  = "expired"
	// CertStatusAwaitingDNS 手动 DNS-01：已产出 TXT 记录，等待用户在域名商添加并确认。
	CertStatusAwaitingDNS = "awaiting_dns"
)

// DNS 检测状态。
const (
	DNSUnknown  = "unknown"
	DNSOK       = "ok"
	DNSMismatch = "mismatch"
	DNSError    = "error"
)

// User 管理员账号（单管理员模式）。
type User struct {
	ID           int64      `gorm:"primaryKey" json:"id"`
	Username     string     `gorm:"uniqueIndex;size:64;not null" json:"username"`
	PasswordHash string     `gorm:"size:255;not null" json:"-"`
	LastLoginAt  *time.Time `json:"lastLoginAt"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// Session 会话。仅存 token 的 SHA-256 摘要。
type Session struct {
	ID        int64     `gorm:"primaryKey" json:"id"`
	TokenHash string    `gorm:"uniqueIndex;size:64;not null" json:"-"`
	UserID    int64     `gorm:"index;not null" json:"userId"`
	IP        string    `gorm:"size:64" json:"ip"`
	UserAgent string    `gorm:"size:255" json:"userAgent"`
	ExpiresAt time.Time `gorm:"index;not null" json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
}

// BaseDomain 基础域名，例如 a.domain.com。
type BaseDomain struct {
	ID                 int64      `gorm:"primaryKey" json:"id"`
	Domain             string     `gorm:"uniqueIndex;size:255;not null" json:"domain"`
	Remark             string     `gorm:"size:255" json:"remark"`
	Enabled            bool       `gorm:"not null" json:"enabled"`
	IsDefault          bool       `gorm:"not null" json:"isDefault"`
	DefaultTLSStrategy string     `gorm:"size:32;not null;default:auto" json:"defaultTlsStrategy"`
	DNSStatus          string     `gorm:"size:16;not null;default:unknown" json:"dnsStatus"`
	DNSDetail          string     `gorm:"size:512" json:"dnsDetail"`
	DNSCheckedAt       *time.Time `json:"dnsCheckedAt"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	// 非持久化字段，用于列表展示统计。
	ProxyCount int64 `gorm:"-" json:"proxyCount"`
}

// AdvancedConfig 代理服务的高级设置，序列化后存入 proxy_services.advanced_config。
type AdvancedConfig struct {
	// HTTPRedirect 是否将 HTTP 请求跳转到 HTTPS。为空时使用系统默认策略。
	HTTPRedirect *bool `json:"httpRedirect,omitempty"`
	// HostHeader 转发时使用的 Host 请求头，为空表示保留原始 Host。
	HostHeader string `json:"hostHeader,omitempty"`
	// RequestHeaders 自定义请求头。
	RequestHeaders map[string]string `json:"requestHeaders,omitempty"`
	// ResponseHeaders 自定义响应头。
	ResponseHeaders map[string]string `json:"responseHeaders,omitempty"`
	// ConnectTimeout 连接上游超时（秒），0 表示使用系统默认值。
	ConnectTimeout int `json:"connectTimeout,omitempty"`
	// ResponseHeaderTimeout 等待上游响应头超时（秒），0 表示使用系统默认值。
	ResponseHeaderTimeout int `json:"responseHeaderTimeout,omitempty"`
	// SkipTLSVerify 跳过上游 TLS 校验。默认 false，且界面上需要显式确认。
	SkipTLSVerify bool `json:"skipTlsVerify,omitempty"`
	// WebSocket 保留字段，Caddy 默认支持 WebSocket，无需额外配置。
	WebSocket bool `json:"webSocket,omitempty"`
}

// ProxyService 反向代理服务。
type ProxyService struct {
	ID             int64     `gorm:"primaryKey" json:"id"`
	Name           string    `gorm:"size:128;not null" json:"name"`
	BaseDomainID   int64     `gorm:"index;not null" json:"baseDomainId"`
	Subdomain      string    `gorm:"size:63;not null" json:"subdomain"`
	FullDomain     string    `gorm:"uniqueIndex;size:255;not null" json:"fullDomain"`
	TargetScheme   string    `gorm:"size:8;not null;default:http" json:"targetScheme"`
	TargetHost     string    `gorm:"size:255;not null" json:"targetHost"`
	TargetPort     int       `gorm:"not null" json:"targetPort"`
	Enabled        bool      `gorm:"not null" json:"enabled"`
	TLSMode        string    `gorm:"size:32;not null;default:inherit" json:"tlsMode"`
	CertificateID  *int64    `gorm:"index" json:"certificateId"`
	SyncStatus     string    `gorm:"size:16;not null;default:pending" json:"syncStatus"`
	SyncError      string    `gorm:"size:1024" json:"syncError"`
	AppliedTLSMode string    `gorm:"size:32" json:"appliedTlsMode"`
	AdvancedConfig string    `gorm:"type:text" json:"-"`
	HealthStatus   string    `gorm:"size:16;not null;default:unknown" json:"healthStatus"`
	HealthError    string    `gorm:"size:512" json:"healthError"`
	HealthChecked  *time.Time `json:"healthCheckedAt"`
	LastSyncedAt   *time.Time `json:"lastSyncedAt"`
	ResolvedIPs    string    `gorm:"size:512" json:"resolvedIps"`
	SubdomainMode  string    `gorm:"size:16;default:auto" json:"subdomainMode"`
	Remark         string    `gorm:"size:255" json:"remark"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`

	// AdvancedView 供接口返回的可读高级配置（不落库）。
	AdvancedView *AdvancedConfig `gorm:"-" json:"advanced,omitempty"`

	BaseDomain *BaseDomain `gorm:"foreignKey:BaseDomainID" json:"baseDomain,omitempty"`
	Certificate *Certificate `gorm:"foreignKey:CertificateID" json:"certificate,omitempty"`
}

// Advanced 反序列化高级配置，失败时返回空配置。
func (p *ProxyService) Advanced() AdvancedConfig {
	var ac AdvancedConfig
	if p.AdvancedConfig == "" {
		return ac
	}
	_ = jsonUnmarshal([]byte(p.AdvancedConfig), &ac)
	return ac
}

// SetAdvanced 序列化高级配置。
func (p *ProxyService) SetAdvanced(ac AdvancedConfig) {
	b, err := jsonMarshal(ac)
	if err == nil {
		p.AdvancedConfig = string(b)
	}
}

// FillAdvanced 填充可读的高级配置，供接口返回。
func (p *ProxyService) FillAdvanced() {
	ac := p.Advanced()
	p.AdvancedView = &ac
}

// Certificate 证书业务元数据。私钥与证书内容由 Caddy 存储/文件系统管理。
type Certificate struct {
	ID            int64      `gorm:"primaryKey" json:"id"`
	Name          string     `gorm:"size:128;not null" json:"name"`
	Type          string     `gorm:"size:32;not null" json:"type"`
	PrimaryDomain string     `gorm:"size:255;index;not null" json:"primaryDomain"`
	SANDomains    string     `gorm:"type:text" json:"-"`
	Issuer        string     `gorm:"size:255" json:"issuer"`
	Serial        string     `gorm:"size:128" json:"serial"`
	NotBefore     *time.Time `json:"notBefore"`
	NotAfter      *time.Time `json:"notAfter"`
	Fingerprint   string     `gorm:"size:128" json:"fingerprint"`
	Status        string     `gorm:"size:16;index;not null" json:"status"`
	AutoRenew     bool       `gorm:"not null" json:"autoRenew"`
	BaseDomainID  *int64     `gorm:"index" json:"baseDomainId"`
	DNSProviderID *int64     `gorm:"index" json:"dnsProviderId"`
	CertPath      string     `gorm:"size:512" json:"-"`
	KeyPath       string     `gorm:"size:512" json:"-"`
	LastError     string     `gorm:"size:1024" json:"lastError"`
	// ChallengeMode 验证方式：auto（HTTP-01 / DNS API 自动）或 manual（用户手动添加 TXT 记录）。
	ChallengeMode string `gorm:"size:16" json:"challengeMode"`
	// DNSRecordName / DNSRecordValue 手动验证时需要在域名商添加的 TXT 记录。
	DNSRecordName  string     `gorm:"size:255" json:"dnsRecordName"`
	DNSRecordValue string     `gorm:"type:text" json:"dnsRecordValue"`
	AwaitUntil     *time.Time `json:"awaitUntil"`
	RequestedAt   *time.Time `json:"requestedAt"`
	IssuedAt      *time.Time `json:"issuedAt"`
	RenewedAt     *time.Time `json:"renewedAt"`
	Remark        string     `gorm:"size:255" json:"remark"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`

	// 非持久化字段。
	ProxyCount int64    `gorm:"-" json:"proxyCount"`
	SANView    []string `gorm:"-" json:"sans"`
}

// SANList 返回 SAN 列表。
func (c *Certificate) SANList() []string {
	if c.SANDomains == "" {
		return []string{}
	}
	var out []string
	if err := jsonUnmarshal([]byte(c.SANDomains), &out); err != nil {
		return []string{}
	}
	return out
}

// FillSAN 填充可读的 SAN 列表，供接口返回。
func (c *Certificate) FillSAN() {
	c.SANView = c.SANList()
}

// SetSANList 写入 SAN 列表。
func (c *Certificate) SetSANList(names []string) {
	if names == nil {
		names = []string{}
	}
	b, err := jsonMarshal(names)
	if err == nil {
		c.SANDomains = string(b)
	}
}

// DNSProvider DNS Provider 配置。凭据以 AES-256-GCM 密文存储。
type DNSProvider struct {
	ID             int64      `gorm:"primaryKey" json:"id"`
	Name           string     `gorm:"size:128;not null" json:"name"`
	Type           string     `gorm:"size:32;not null;default:tencentcloud" json:"type"`
	CredentialsRaw []byte     `gorm:"type:blob" json:"-"`
	SecretIDHint   string     `gorm:"size:64" json:"secretIdHint"`
	Enabled        bool       `gorm:"not null" json:"enabled"`
	LastCheckState string     `gorm:"size:16;not null;default:unknown" json:"lastCheckStatus"`
	LastCheckError string     `gorm:"size:512" json:"lastCheckError"`
	LastCheckAt    *time.Time `json:"lastCheckAt"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
}

// SystemSetting 系统设置，按 key 存储，value 为 JSON 文本。
type SystemSetting struct {
	Key       string    `gorm:"primaryKey;size:64" json:"key"`
	Value     string    `gorm:"type:text" json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// OperationLog 操作日志。禁止写入密码、私钥、密钥等敏感内容。
type OperationLog struct {
	ID         int64     `gorm:"primaryKey" json:"id"`
	Action     string    `gorm:"size:64;index;not null" json:"action"`
	TargetType string    `gorm:"size:32" json:"targetType"`
	TargetID   string    `gorm:"size:64" json:"targetId"`
	TargetName string    `gorm:"size:255" json:"targetName"`
	Result     string    `gorm:"size:16;index;not null" json:"result"`
	Message    string    `gorm:"size:512" json:"message"`
	Error      string    `gorm:"size:1024" json:"error"`
	Actor      string    `gorm:"size:64" json:"actor"`
	IP         string    `gorm:"size:64" json:"ip"`
	CreatedAt  time.Time `gorm:"index" json:"createdAt"`
}

// SchemaVersion 记录数据库结构版本，便于后续升级迁移。
type SchemaVersion struct {
	Version   int       `gorm:"primaryKey" json:"version"`
	AppliedAt time.Time `json:"appliedAt"`
}

// AllModels 返回需要自动迁移的全部模型。
func AllModels() []any {
	return []any{
		&User{}, &Session{}, &BaseDomain{}, &ProxyService{}, &Certificate{},
		&DNSProvider{}, &SystemSetting{}, &OperationLog{}, &SchemaVersion{},
	}
}
