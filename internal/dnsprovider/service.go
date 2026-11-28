package dnsprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/libdns/tencentcloud"
	"gorm.io/gorm"

	"proxygate/internal/apperr"
	"proxygate/internal/storage"
)

// Credentials 凭据明文，仅在内存中使用，绝不返回前端或写入日志。
type Credentials struct {
	SecretID  string `json:"secretId"`
	SecretKey string `json:"secretKey"`
}

// Service DNS Provider 服务。
type Service struct {
	db     *gorm.DB
	cipher *Cipher
}

// New 创建 DNS Provider 服务。
func New(db *gorm.DB, masterKey []byte) (*Service, error) {
	c, err := NewCipher(masterKey)
	if err != nil {
		return nil, err
	}
	return &Service{db: db, cipher: c}, nil
}

// Input 新增/修改入参。SecretKey 为空表示不修改已有凭据。
type Input struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	SecretID  string `json:"secretId"`
	SecretKey string `json:"secretKey"`
	Enabled   bool   `json:"enabled"`
}

// List 返回全部 Provider（不含凭据）。
func (s *Service) List() ([]storage.DNSProvider, error) {
	var rows []storage.DNSProvider
	if err := s.db.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, apperr.Internal("读取 DNS Provider 失败", err)
	}
	return rows, nil
}

// Get 读取单个 Provider。
func (s *Service) Get(id int64) (*storage.DNSProvider, error) {
	var p storage.DNSProvider
	if err := s.db.First(&p, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperr.NotFound("DNS Provider 不存在")
		}
		return nil, apperr.Internal("读取 DNS Provider 失败", err)
	}
	return &p, nil
}

// Create 新增 Provider，凭据加密入库。
func (s *Service) Create(in Input) (*storage.DNSProvider, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.BadRequest("名称不能为空")
	}
	typ := strings.TrimSpace(in.Type)
	if typ == "" {
		typ = "tencentcloud"
	}
	if typ != "tencentcloud" {
		return nil, apperr.BadRequest("暂只支持腾讯云 DNSPod")
	}
	if strings.TrimSpace(in.SecretID) == "" || strings.TrimSpace(in.SecretKey) == "" {
		return nil, apperr.BadRequest("SecretId 与 SecretKey 不能为空")
	}
	enc, err := s.encrypt(Credentials{SecretID: in.SecretID, SecretKey: in.SecretKey})
	if err != nil {
		return nil, apperr.Internal("加密凭据失败", err)
	}
	row := &storage.DNSProvider{
		Name:           name,
		Type:           typ,
		CredentialsRaw: enc,
		SecretIDHint:   maskSecret(in.SecretID),
		Enabled:        in.Enabled,
		LastCheckState: "unknown",
	}
	if err := s.db.Create(row).Error; err != nil {
		return nil, apperr.Internal("保存 DNS Provider 失败", err)
	}
	return row, nil
}

// Update 修改 Provider。SecretKey 留空时保留原凭据。
func (s *Service) Update(id int64, in Input) (*storage.DNSProvider, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, apperr.BadRequest("名称不能为空")
	}
	row.Name = name
	row.Enabled = in.Enabled
	if strings.TrimSpace(in.SecretID) != "" || strings.TrimSpace(in.SecretKey) != "" {
		cur, cerr := s.Credentials(id)
		if cerr != nil {
			return nil, apperr.Internal("读取原有凭据失败", cerr)
		}
		if strings.TrimSpace(in.SecretID) != "" {
			cur.SecretID = strings.TrimSpace(in.SecretID)
		}
		if strings.TrimSpace(in.SecretKey) != "" {
			cur.SecretKey = strings.TrimSpace(in.SecretKey)
		}
		if cur.SecretID == "" || cur.SecretKey == "" {
			return nil, apperr.BadRequest("SecretId 与 SecretKey 不能为空")
		}
		enc, err := s.encrypt(cur)
		if err != nil {
			return nil, apperr.Internal("加密凭据失败", err)
		}
		row.CredentialsRaw = enc
		row.SecretIDHint = maskSecret(cur.SecretID)
	}
	if err := s.db.Save(row).Error; err != nil {
		return nil, apperr.Internal("保存 DNS Provider 失败", err)
	}
	return row, nil
}

// Delete 删除 Provider，先检查证书引用。
func (s *Service) Delete(id int64) error {
	var used int64
	if err := s.db.Model(&storage.Certificate{}).Where("dns_provider_id = ?", id).Count(&used).Error; err != nil {
		return apperr.Internal("检查证书引用失败", err)
	}
	if used > 0 {
		return apperr.Conflict("该 DNS Provider 仍被证书引用，请先在证书管理中处理")
	}
	if err := s.db.Delete(&storage.DNSProvider{}, id).Error; err != nil {
		return apperr.Internal("删除 DNS Provider 失败", err)
	}
	return nil
}

// Credentials 解密并返回凭据。仅供内部使用（Caddy 配置与连通性测试）。
func (s *Service) Credentials(id int64) (Credentials, error) {
	var row storage.DNSProvider
	if err := s.db.First(&row, id).Error; err != nil {
		return Credentials{}, err
	}
	if len(row.CredentialsRaw) == 0 {
		return Credentials{}, fmt.Errorf("凭据为空")
	}
	plain, err := s.cipher.Decrypt(row.CredentialsRaw)
	if err != nil {
		return Credentials{}, fmt.Errorf("解密凭据失败: %w", err)
	}
	var c Credentials
	if err := json.Unmarshal(plain, &c); err != nil {
		return Credentials{}, fmt.Errorf("解析凭据失败: %w", err)
	}
	return c, nil
}

// Test 检测凭据可用性：读取指定域名（或根域）的解析记录。
//
// 只做只读操作，不会修改任何 DNS 记录。
func (s *Service) Test(ctx context.Context, id int64, zone string) (int, error) {
	row, err := s.Get(id)
	if err != nil {
		return 0, err
	}
	zone = strings.TrimSpace(zone)
	if zone == "" {
		zone = row.Name
	}
	zone = strings.TrimPrefix(strings.TrimPrefix(zone, "*."), ".")
	if !strings.Contains(zone, ".") {
		s.markCheck(row.ID, "failed", "请填写用于检测的域名（例如 example.com）")
		return 0, apperr.BadRequest("请填写用于检测的域名，例如 example.com")
	}
	cred, err := s.Credentials(id)
	if err != nil {
		s.markCheck(row.ID, "failed", "凭据解密失败")
		return 0, apperr.Internal("凭据解密失败", err)
	}
	p := &tencentcloud.Provider{SecretId: cred.SecretID, SecretKey: cred.SecretKey}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	recs, err := p.GetRecords(callCtx, zone)
	if err != nil {
		msg := redact(err.Error(), cred)
		s.markCheck(row.ID, "failed", msg)
		return 0, apperr.Wrap(400, 40010, "DNS Provider 检测失败："+msg, err)
	}
	s.markCheck(row.ID, "ok", "")
	return len(recs), nil
}

func (s *Service) markCheck(id int64, state, msg string) {
	now := time.Now().UTC()
	_ = s.db.Model(&storage.DNSProvider{}).Where("id = ?", id).Updates(map[string]any{
		"last_check_state": state,
		"last_check_error": truncate(msg, 500),
		"last_check_at":    now,
	}).Error
}

func (s *Service) encrypt(c Credentials) ([]byte, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	return s.cipher.Encrypt(b)
}

// maskSecret 只保留 SecretId 首尾各 4 位，用于界面展示。
func maskSecret(id string) string {
	if len(id) <= 8 {
		return "****"
	}
	return id[:4] + "****" + id[len(id)-4:]
}

// redact 移除错误信息中可能出现的密钥。
func redact(msg string, c Credentials) string {
	if c.SecretKey != "" {
		msg = strings.ReplaceAll(msg, c.SecretKey, "****")
	}
	if c.SecretID != "" {
		msg = strings.ReplaceAll(msg, c.SecretID, "****")
	}
	return truncate(msg, 400)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
