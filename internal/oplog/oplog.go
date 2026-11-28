// Package oplog 记录管理操作日志。
//
// 日志采用异步批量写入，写满时丢弃而不是阻塞请求；任何调用方都不得传入
// 密码、私钥、DNS 密钥或认证令牌。
package oplog

import (
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"proxygate/internal/storage"
)

// 操作动作常量。
const (
	ActionLogin          = "auth.login"
	ActionLoginFailed    = "auth.login_failed"
	ActionLogout         = "auth.logout"
	ActionPasswordChange = "auth.password_change"
	ActionSetup          = "auth.setup"
	ActionProxyCreate    = "proxy.create"
	ActionProxyUpdate    = "proxy.update"
	ActionProxyDelete    = "proxy.delete"
	ActionProxyEnable    = "proxy.enable"
	ActionProxyDisable   = "proxy.disable"
	ActionProxyReload    = "proxy.reload"
	ActionProxyTest      = "proxy.test"
	ActionDomainCreate   = "domain.create"
	ActionDomainUpdate   = "domain.update"
	ActionDomainDelete   = "domain.delete"
	ActionDomainCheck    = "domain.check"
	ActionCertRequest    = "cert.request"
	ActionCertImport     = "cert.import"
	ActionCertDelete     = "cert.delete"
	ActionCertRetry      = "cert.retry"
	ActionCertRenewed    = "cert.renewed"
	ActionCertFailed     = "cert.failed"
	ActionDNSProvider    = "dns_provider.change"
	ActionDNSTest        = "dns_provider.test"
	ActionSettings       = "settings.update"
	ActionEngineApply    = "engine.apply"
)

// Entry 一条操作日志。
type Entry struct {
	Action     string
	TargetType string
	TargetID   string
	TargetName string
	Result     string
	Message    string
	Error      string
	Actor      string
	IP         string
}

// Query 查询条件。
type Query struct {
	Action   string
	Result   string
	Keyword  string
	From     *time.Time
	To       *time.Time
	Page     int
	PageSize int
}

// Service 日志服务。
type Service struct {
	db   *gorm.DB
	ch   chan Entry
	once sync.Once
	done chan struct{}
}

// New 创建日志服务并启动后台写入协程。
func New(db *gorm.DB) *Service {
	s := &Service{
		db:   db,
		ch:   make(chan Entry, 512),
		done: make(chan struct{}),
	}
	go s.loop()
	return s
}

func (s *Service) loop() {
	defer close(s.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	buf := make([]storage.OperationLog, 0, 64)
	flush := func() {
		if len(buf) == 0 {
			return
		}
		batch := make([]storage.OperationLog, len(buf))
		copy(batch, buf)
		buf = buf[:0]
		_ = s.db.CreateInBatches(&batch, 64).Error
	}
	for {
		select {
		case e, ok := <-s.ch:
			if !ok {
				flush()
				return
			}
			buf = append(buf, toRow(e))
			if len(buf) >= 64 {
				flush()
			}
		case <-ticker.C:
			flush()
		}
	}
}

// Close 停止写入协程并落盘剩余日志。
func (s *Service) Close() {
	s.once.Do(func() {
		close(s.ch)
		<-s.done
	})
}

// Write 异步写入一条日志。
func (s *Service) Write(e Entry) {
	if e.Result == "" {
		e.Result = "success"
	}
	select {
	case s.ch <- e:
	default:
		// 队列已满，丢弃，避免阻塞业务请求。
	}
}

// Query 分页查询日志。
func (s *Service) Query(q Query) ([]storage.OperationLog, int64, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize < 1 || q.PageSize > 200 {
		q.PageSize = 20
	}
	tx := s.db.Model(&storage.OperationLog{})
	if q.Action != "" {
		tx = tx.Where("action = ?", q.Action)
	}
	if q.Result != "" {
		tx = tx.Where("result = ?", q.Result)
	}
	if q.Keyword != "" {
		kw := "%" + strings.TrimSpace(q.Keyword) + "%"
		tx = tx.Where("target_name LIKE ? OR message LIKE ? OR error LIKE ?", kw, kw, kw)
	}
	if q.From != nil {
		tx = tx.Where("created_at >= ?", *q.From)
	}
	if q.To != nil {
		tx = tx.Where("created_at <= ?", *q.To)
	}
	var total int64
	if err := tx.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []storage.OperationLog
	err := tx.Order("id DESC").Offset((q.Page - 1) * q.PageSize).Limit(q.PageSize).Find(&rows).Error
	return rows, total, err
}

// Purge 删除超过保留期的日志。
func (s *Service) Purge(retentionDays int) (int64, error) {
	if retentionDays < 1 {
		retentionDays = 30
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays)
	res := s.db.Where("created_at < ?", cutoff).Delete(&storage.OperationLog{})
	return res.RowsAffected, res.Error
}

// Actions 返回可用的动作列表，供前端筛选。
func Actions() []string {
	return []string{
		ActionLogin, ActionLoginFailed, ActionLogout, ActionPasswordChange, ActionSetup,
		ActionProxyCreate, ActionProxyUpdate, ActionProxyDelete, ActionProxyEnable,
		ActionProxyDisable, ActionProxyReload, ActionProxyTest,
		ActionDomainCreate, ActionDomainUpdate, ActionDomainDelete, ActionDomainCheck,
		ActionCertRequest, ActionCertImport, ActionCertDelete, ActionCertRetry,
		ActionCertRenewed, ActionCertFailed, ActionDNSProvider, ActionDNSTest,
		ActionSettings, ActionEngineApply,
	}
}

func toRow(e Entry) storage.OperationLog {
	return storage.OperationLog{
		Action:     truncate(e.Action, 64),
		TargetType: truncate(e.TargetType, 32),
		TargetID:   truncate(e.TargetID, 64),
		TargetName: truncate(e.TargetName, 255),
		Result:     truncate(e.Result, 16),
		Message:    truncate(e.Message, 512),
		Error:      truncate(e.Error, 1024),
		Actor:      truncate(e.Actor, 64),
		IP:         truncate(e.IP, 64),
		CreatedAt:  time.Now().UTC(),
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
