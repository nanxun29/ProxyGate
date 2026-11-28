package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/caddyserver/caddy/v2"
	"gorm.io/gorm"

	"proxygate/internal/apperr"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

// CredentialDecryptor 解密 DNS Provider 凭据。
type CredentialDecryptor func(providerID int64) (ProviderCredentials, error)

// Options 引擎参数。
type Options struct {
	DB          *gorm.DB
	Settings    *settings.Service
	Decrypt     CredentialDecryptor
	HTTPListen  []string
	HTTPSListen []string
	HTTPPort    int
	HTTPSPort   int
	CertRoot    string
	LogPath     string
	LastGood    string
}

// Status 引擎运行状态。
type Status struct {
	Running        bool       `json:"running"`
	StartedAt      *time.Time `json:"startedAt"`
	LastAppliedAt  *time.Time `json:"lastAppliedAt"`
	LastError      string     `json:"lastError"`
	ConfigVersion  int64      `json:"configVersion"`
	PublishedHosts int        `json:"publishedHosts"`
	LastReason     string     `json:"lastReason"`
	StoragePath    string     `json:"storagePath"`
	LogPath        string     `json:"logPath"`
	ListenHTTP     []string   `json:"listenHttp"`
	ListenHTTPS    []string   `json:"listenHttps"`
}

// Service 内嵌 Caddy 的代理引擎。
//
// 数据库是期望配置的唯一事实来源；每次变更都以串行方式编译并加载新配置，
// 加载失败时保留上一次有效配置继续对外服务。
type Service struct {
	opts Options

	mu       sync.Mutex
	status   Status
	lastJSON []byte
	running  bool
}

// New 创建引擎。
func New(opts Options) *Service {
	return &Service{
		opts: opts,
		status: Status{
			StoragePath: opts.CertRoot,
			LogPath:     opts.LogPath,
			ListenHTTP:  opts.HTTPListen,
			ListenHTTPS: opts.HTTPSListen,
		},
	}
}

// Start 从数据库恢复配置并启动内嵌代理引擎。
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 把 Caddy 的自动保存配置固定到数据目录，避免写入用户家目录。
	caddy.ConfigAutosavePath = filepath.Join(filepath.Dir(s.opts.LastGood), "autosave.json")

	now := time.Now().UTC()
	s.status.StartedAt = &now

	if err := s.applyLocked(ctx, "启动时加载配置"); err != nil {
		// 数据库配置不可用时，尝试回退到上一次有效配置，保证已有代理继续服务。
		if fbErr := s.loadLastGood(ctx); fbErr != nil {
			s.status.LastError = err.Error()
			s.status.Running = false
			slog.Error("代理引擎启动失败", "error", err)
			return err
		}
		s.status.Running = true
		s.status.LastError = err.Error()
		slog.Warn("数据库配置加载失败，已回退到上一次有效配置", "error", err)
		return nil
	}
	s.status.Running = true
	return nil
}

// Apply 重新编译并加载配置。
func (s *Service) Apply(ctx context.Context, reason string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.applyLocked(ctx, reason)
}

func (s *Service) applyLocked(ctx context.Context, reason string) error {
	snap, err := s.loadSnapshot()
	if err != nil {
		s.status.LastError = err.Error()
		return apperr.Internal("读取代理配置失败", err)
	}
	res, cfg, err := s.buildAndValidate(snap)
	if err != nil {
		s.status.LastError = err.Error()
		_ = s.markSyncFailure(err.Error())
		return apperr.Wrap(500, 50010, "代理配置生成失败，已保留上一次有效配置", err)
	}

	jsonBytes, err := json.Marshal(cfg)
	if err != nil {
		s.status.LastError = err.Error()
		return apperr.Internal("序列化代理配置失败", err)
	}

	// 配置未变化时不重复加载，避免无谓地中断已有连接。
	if len(s.lastJSON) > 0 && string(s.lastJSON) == string(jsonBytes) {
		s.markApplied(res)
		s.status.LastAppliedAt = timePtr(time.Now().UTC())
		s.status.LastReason = reason
		return nil
	}

	loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := caddyLoad(loadCtx, jsonBytes); err != nil {
		s.status.LastError = err.Error()
		s.status.Running = s.running
		_ = s.markSyncFailure(err.Error())
		slog.Error("加载代理配置失败，保留上一次有效配置", "error", err, "reason", reason)
		return apperr.Wrap(500, 50011, "代理配置加载失败，已保留上一次有效配置："+err.Error(), err)
	}

	s.lastJSON = jsonBytes
	s.running = true
	s.persistLastGood(jsonBytes)
	s.markApplied(res)
	now := time.Now().UTC()
	s.status.Running = true
	s.status.LastAppliedAt = &now
	s.status.LastError = ""
	s.status.ConfigVersion++
	s.status.PublishedHosts = len(res.Hosts)
	s.status.LastReason = reason
	slog.Info("代理配置已生效", "version", s.status.ConfigVersion, "hosts", len(res.Hosts), "reason", reason)
	return nil
}

// buildAndValidate 编译并做结构校验。
func (s *Service) buildAndValidate(snap *Snapshot) (*BuildResult, map[string]any, error) {
	res, cfg, err := Build(snap)
	if err != nil {
		return nil, nil, err
	}
	if err := Validate(cfg, snap); err != nil {
		return nil, nil, err
	}
	return res, cfg, nil
}

// loadSnapshot 从数据库读取构建配置所需的完整快照。
func (s *Service) loadSnapshot() (*Snapshot, error) {
	set, err := s.opts.Settings.Get()
	if err != nil {
		return nil, err
	}
	snap := &Snapshot{
		Settings:    set,
		Credentials: map[int64]ProviderCredentials{},
		CertRoot:    s.opts.CertRoot,
		HTTPListen:  s.opts.HTTPListen,
		HTTPSListen: s.opts.HTTPSListen,
		HTTPPort:    s.opts.HTTPPort,
		HTTPSPort:   s.opts.HTTPSPort,
		LogPath:     s.opts.LogPath,
	}
	if err := s.opts.DB.Find(&snap.Domains).Error; err != nil {
		return nil, err
	}
	if err := s.opts.DB.Order("id ASC").Find(&snap.Proxies).Error; err != nil {
		return nil, err
	}
	if err := s.opts.DB.Find(&snap.Certificates).Error; err != nil {
		return nil, err
	}
	if s.opts.Decrypt != nil {
		var providers []storage.DNSProvider
		if err := s.opts.DB.Where("enabled = ?", true).Find(&providers).Error; err != nil {
			return nil, err
		}
		for _, p := range providers {
			cred, err := s.opts.Decrypt(p.ID)
			if err != nil {
				slog.Warn("DNS Provider 凭据解密失败", "id", p.ID, "error", err)
				continue
			}
			snap.Credentials[p.ID] = cred
		}
	}
	return snap, nil
}

// markApplied 更新代理的配置应用状态。
func (s *Service) markApplied(res *BuildResult) {
	now := time.Now().UTC()
	var proxies []storage.ProxyService
	if err := s.opts.DB.Select("id", "tls_mode", "certificate_id").Find(&proxies).Error; err != nil {
		return
	}
	for _, p := range proxies {
		mode, ok := res.Resolved[p.ID]
		if !ok {
			mode = storage.TLSOff
		}
		_ = s.opts.DB.Model(&storage.ProxyService{}).Where("id = ?", p.ID).Updates(map[string]any{
			"sync_status":      storage.SyncApplied,
			"sync_error":       "",
			"applied_tls_mode": mode,
			"last_synced_at":   now,
		}).Error
	}
}

func (s *Service) markSyncFailure(msg string) error {
	return s.opts.DB.Model(&storage.ProxyService{}).
		Where("sync_status <> ?", storage.SyncFailed).
		Updates(map[string]any{
			"sync_status": storage.SyncFailed,
			"sync_error":  truncate(msg, 1000),
		}).Error
}

func (s *Service) persistLastGood(b []byte) {
	if s.opts.LastGood == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.opts.LastGood), 0o750); err != nil {
		return
	}
	tmp := s.opts.LastGood + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		slog.Warn("写入上一次有效配置失败", "error", err)
		return
	}
	if err := os.Rename(tmp, s.opts.LastGood); err != nil {
		slog.Warn("替换上一次有效配置失败", "error", err)
	}
}

func (s *Service) loadLastGood(ctx context.Context) error {
	if s.opts.LastGood == "" {
		return fmt.Errorf("未配置回退文件")
	}
	b, err := os.ReadFile(s.opts.LastGood)
	if err != nil {
		return err
	}
	loadCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := caddyLoad(loadCtx, b); err != nil {
		return err
	}
	s.lastJSON = b
	s.running = true
	return nil
}

// Status 返回引擎状态快照。
func (s *Service) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Running = st.Running && s.running
	return st
}

// Stop 优雅关闭内嵌代理引擎。
func (s *Service) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.running {
		return nil
	}
	err := caddy.Stop()
	s.running = false
	s.status.Running = false
	return err
}

// StatusSummary 返回给前端的状态文本。
func (s *Service) StatusSummary() string {
	st := s.Status()
	if !st.Running {
		return "代理引擎未运行"
	}
	if st.LastError != "" {
		return "代理引擎运行中，最近一次配置加载失败"
	}
	return "代理引擎运行中"
}

// caddyLoad 隔离对 Caddy 的直接调用，便于测试替换。
var caddyLoad = func(ctx context.Context, cfg []byte) error {
	_ = ctx
	return caddy.Load(cfg, true)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func timePtr(t time.Time) *time.Time { return &t }
