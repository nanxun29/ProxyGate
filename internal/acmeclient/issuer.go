// Package acmeclient 提供 ACME 交互式签发能力：由用户手动添加 DNS TXT 记录后再触发验证。
//
// 自动签发（HTTP-01 / DNS API）仍由内嵌的 Caddy 完成；本包只用于“用户自己指定解析值”
// 这种必须人工介入的场景，底层复用 Caddy 同源的 acmez 库，不重复实现 ACME 协议细节。
package acmeclient

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mholt/acmez/v3"
	"github.com/mholt/acmez/v3/acme"
)

// Config 签发器配置。
type Config struct {
	// Directory ACME 目录地址（生产或测试环境）。
	Directory string
	// Email ACME 联系邮箱，可为空。
	Email string
	// AccountKeyPath ACME 账户私钥文件路径（自动创建，0600）。
	AccountKeyPath string
	Logger         *slog.Logger
	UserAgent      string
}

// Issuer 基于 acmez 的证书签发器。
type Issuer struct {
	cfg Config
}

// New 创建签发器。
func New(cfg Config) *Issuer {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = "ProxyGate"
	}
	return &Issuer{cfg: cfg}
}

// ManualSolver 手动 DNS-01 挑战处理器：
// Present 阶段把需要添加的 TXT 记录交给上层展示，Wait 阶段阻塞直到用户确认或超时。
type ManualSolver struct {
	onPresent func(name, value string)
	timeout   time.Duration

	confirmed chan struct{}
	once      sync.Once

	mu        sync.Mutex
	presented bool
	recName   string
	recValue  string
}

// NewManualSolver 创建手动挑战处理器。timeout 为等待用户添加记录的最长时间。
func NewManualSolver(onPresent func(name, value string), timeout time.Duration) *ManualSolver {
	if timeout <= 0 {
		timeout = 30 * time.Minute
	}
	return &ManualSolver{onPresent: onPresent, timeout: timeout, confirmed: make(chan struct{})}
}

// Present 实现 acmez.Solver。
func (s *ManualSolver) Present(_ context.Context, ch acme.Challenge) error {
	name := ch.DNS01TXTRecordName()
	value := ch.DNS01KeyAuthorization()
	s.mu.Lock()
	s.presented = true
	s.recName = name
	s.recValue = value
	s.mu.Unlock()
	if s.onPresent != nil {
		s.onPresent(name, value)
	}
	return nil
}

// Wait 实现 acmez.Waiter：阻塞直到用户确认记录已添加。
func (s *ManualSolver) Wait(ctx context.Context, _ acme.Challenge) error {
	timer := time.NewTimer(s.timeout)
	defer timer.Stop()
	select {
	case <-s.confirmed:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("验证流程已取消: %w", ctx.Err())
	case <-timer.C:
		return fmt.Errorf("等待添加 DNS 记录超时（%s），请重新发起申请", s.timeout)
	}
}

// CleanUp 实现 acmez.Solver。
func (s *ManualSolver) CleanUp(context.Context, acme.Challenge) error { return nil }

// Confirm 由用户确认“解析已添加”，放行验证。重复调用安全。
func (s *ManualSolver) Confirm() bool {
	done := false
	s.once.Do(func() {
		done = true
		close(s.confirmed)
	})
	return done
}

// Record 返回 Present 阶段生成的 TXT 记录名与记录值。
func (s *ManualSolver) Record() (name, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recName, s.recValue
}

// Presented 是否已经产出过 TXT 记录。
func (s *ManualSolver) Presented() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.presented
}

// Obtain 使用 DNS-01 + 人工添加记录的方式为单个域名申请证书。
//
// 返回 PEM 证书链（站点证书在前）与 PEM 私钥。
func (i *Issuer) Obtain(ctx context.Context, domain string, solver *ManualSolver) (certPEM, keyPEM []byte, err error) {
	domain = strings.TrimSpace(domain)
	if domain == "" {
		return nil, nil, fmt.Errorf("域名不能为空")
	}

	ac := &acme.Client{
		Directory:   i.cfg.Directory,
		Logger:      i.cfg.Logger,
		UserAgent:   i.cfg.UserAgent,
		PollTimeout: 5 * time.Minute,
	}
	client := &acmez.Client{
		Client: ac,
		ChallengeSolvers: map[string]acmez.Solver{
			acme.ChallengeTypeDNS01: solver,
		},
	}

	accountKey, err := i.ensureAccountKey()
	if err != nil {
		return nil, nil, err
	}
	acct := acme.Account{
		PrivateKey:           accountKey,
		TermsOfServiceAgreed: true,
	}
	if i.cfg.Email != "" {
		acct.Contact = []string{"mailto:" + i.cfg.Email}
	}
	// NewAccount 对同一把账户密钥是幂等的：已存在则返回已有账户，不存在则创建。
	acct, err = client.NewAccount(ctx, acct)
	if err != nil {
		return nil, nil, fmt.Errorf("注册/读取 ACME 账户失败: %w", err)
	}

	certKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("生成证书私钥失败: %w", err)
	}

	certs, err := client.ObtainCertificateForSANs(ctx, acct, certKey, []string{domain})
	if err != nil {
		return nil, nil, err
	}
	if len(certs) == 0 || len(certs[0].ChainPEM) == 0 {
		return nil, nil, fmt.Errorf("CA 未返回证书内容")
	}

	keyDER, err := x509.MarshalPKCS8PrivateKey(certKey)
	if err != nil {
		return nil, nil, fmt.Errorf("编码私钥失败: %w", err)
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	return certs[0].ChainPEM, keyPEM, nil
}

// ensureAccountKey 读取或生成 ACME 账户私钥（ECDSA P-256）。
func (i *Issuer) ensureAccountKey() (crypto.Signer, error) {
	if b, err := os.ReadFile(i.cfg.AccountKeyPath); err == nil {
		block, _ := pem.Decode(b)
		if block == nil {
			return nil, fmt.Errorf("ACME 账户密钥文件格式无效: %s", i.cfg.AccountKeyPath)
		}
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析 ACME 账户密钥失败: %w", err)
		}
		signer, ok := parsed.(crypto.Signer)
		if !ok {
			return nil, fmt.Errorf("ACME 账户密钥类型不支持")
		}
		return signer, nil
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取 ACME 账户密钥失败: %w", err)
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("生成 ACME 账户密钥失败: %w", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(i.cfg.AccountKeyPath), 0o700); err != nil {
		return nil, err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := os.WriteFile(i.cfg.AccountKeyPath, pemBytes, 0o600); err != nil {
		return nil, fmt.Errorf("写入 ACME 账户密钥失败: %w", err)
	}
	return key, nil
}
