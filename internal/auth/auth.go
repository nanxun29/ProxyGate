// Package auth 实现单管理员认证、会话管理与登录限速。
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"

	"proxygate/internal/storage"
)

// CookieName 会话 Cookie 名称。
const CookieName = "pg_session"

// SessionTTL 会话有效期。
const SessionTTL = 7 * 24 * time.Hour

// 错误定义。
var (
	ErrAlreadyInitialized = errors.New("管理员已初始化")
	ErrNotInitialized     = errors.New("系统尚未初始化管理员")
	ErrInvalidCredentials = errors.New("用户名或密码错误")
	ErrTooManyAttempts    = errors.New("尝试次数过多，请稍后再试")
	ErrSessionInvalid     = errors.New("会话无效或已过期")
	ErrWeakPassword       = errors.New("密码不符合安全要求")
	ErrPasswordMismatch   = errors.New("当前密码不正确")
)

// Service 认证服务。
type Service struct {
	db       *gorm.DB
	limiter  *limiter
	bcryptCost int
}

// New 创建认证服务。
func New(db *gorm.DB) *Service {
	return &Service{
		db:         db,
		limiter:    newLimiter(5, 15*time.Minute),
		bcryptCost: 12,
	}
}

// Initialized 是否已创建管理员。
func (s *Service) Initialized() (bool, error) {
	var count int64
	if err := s.db.Model(&storage.User{}).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Setup 首次运行创建管理员账号。
func (s *Service) Setup(username, password string) (*storage.User, error) {
	initialized, err := s.Initialized()
	if err != nil {
		return nil, err
	}
	if initialized {
		return nil, ErrAlreadyInitialized
	}
	username = strings.TrimSpace(username)
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return nil, fmt.Errorf("生成密码哈希失败: %w", err)
	}
	user := &storage.User{Username: username, PasswordHash: string(hash)}
	if err := s.db.Create(user).Error; err != nil {
		return nil, fmt.Errorf("创建管理员失败: %w", err)
	}
	return user, nil
}

// Login 校验凭据并创建会话。返回明文 token（仅此一次）与过期时间。
func (s *Service) Login(username, password, ip, ua string) (*storage.User, string, time.Time, error) {
	initialized, err := s.Initialized()
	if err != nil {
		return nil, "", time.Time{}, err
	}
	if !initialized {
		return nil, "", time.Time{}, ErrNotInitialized
	}
	key := strings.ToLower(strings.TrimSpace(username)) + "|" + ip
	if !s.limiter.Allow(key) {
		return nil, "", time.Time{}, ErrTooManyAttempts
	}

	var user storage.User
	err = s.db.Where("username = ?", strings.TrimSpace(username)).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			s.limiter.Fail(key)
			// 执行一次等价的哈希比较，降低用户名枚举的时序差异。
			_ = bcrypt.CompareHashAndPassword([]byte("$2a$12$C6UzMDM.H6dfI/f/IKcEe.7Qhq7Y9dQ0vJjTt0m7pQ3Gk8Kx0M1y6"), []byte(password))
			return nil, "", time.Time{}, ErrInvalidCredentials
		}
		return nil, "", time.Time{}, err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		s.limiter.Fail(key)
		return nil, "", time.Time{}, ErrInvalidCredentials
	}
	s.limiter.Reset(key)

	now := time.Now().UTC()
	token, hash, err := newToken()
	if err != nil {
		return nil, "", time.Time{}, err
	}
	sess := &storage.Session{
		TokenHash: hash,
		UserID:    user.ID,
		IP:        truncate(ip, 64),
		UserAgent: truncate(ua, 255),
		ExpiresAt: now.Add(SessionTTL),
		CreatedAt: now,
	}
	if err := s.db.Create(sess).Error; err != nil {
		return nil, "", time.Time{}, fmt.Errorf("创建会话失败: %w", err)
	}
	user.LastLoginAt = &now
	_ = s.db.Model(&user).Update("last_login_at", now).Error
	return &user, token, sess.ExpiresAt, nil
}

// Validate 校验会话 token，并在接近过期时滑动续期。
func (s *Service) Validate(token string) (*storage.User, error) {
	if token == "" {
		return nil, ErrSessionInvalid
	}
	hash := hashToken(token)
	var sess storage.Session
	if err := s.db.Where("token_hash = ?", hash).First(&sess).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrSessionInvalid
		}
		return nil, err
	}
	now := time.Now().UTC()
	if sess.ExpiresAt.Before(now) {
		_ = s.db.Delete(&storage.Session{}, sess.ID).Error
		return nil, ErrSessionInvalid
	}
	// 剩余不足一半时续期。
	if sess.ExpiresAt.Sub(now) < SessionTTL/2 {
		newExp := now.Add(SessionTTL)
		if err := s.db.Model(&storage.Session{}).Where("id = ?", sess.ID).Update("expires_at", newExp).Error; err == nil {
			sess.ExpiresAt = newExp
		}
	}
	var user storage.User
	if err := s.db.First(&user, sess.UserID).Error; err != nil {
		return nil, ErrSessionInvalid
	}
	return &user, nil
}

// Logout 注销当前会话。
func (s *Service) Logout(token string) error {
	if token == "" {
		return nil
	}
	return s.db.Where("token_hash = ?", hashToken(token)).Delete(&storage.Session{}).Error
}

// ChangePassword 修改密码并吊销其他会话。
func (s *Service) ChangePassword(userID int64, oldPassword, newPassword, keepToken string) error {
	var user storage.User
	if err := s.db.First(&user, userID).Error; err != nil {
		return err
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(oldPassword)); err != nil {
		return ErrPasswordMismatch
	}
	if err := ValidatePassword(newPassword); err != nil {
		return err
	}
	if oldPassword == newPassword {
		return fmt.Errorf("新密码不能与当前密码相同")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), 12)
	if err != nil {
		return err
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&user).Update("password_hash", string(hash)).Error; err != nil {
			return err
		}
		q := tx.Where("user_id = ?", userID)
		if keepToken != "" {
			q = q.Where("token_hash <> ?", hashToken(keepToken))
		}
		return q.Delete(&storage.Session{}).Error
	})
}

// PurgeExpired 清理过期会话。
func (s *Service) PurgeExpired() (int64, error) {
	res := s.db.Where("expires_at < ?", time.Now().UTC()).Delete(&storage.Session{})
	return res.RowsAffected, res.Error
}

// ValidateUsername 校验管理员用户名。
func ValidateUsername(name string) error {
	if len(name) < 3 || len(name) > 32 {
		return fmt.Errorf("用户名长度需在 3-32 个字符之间")
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != '.' {
			return fmt.Errorf("用户名只能包含字母、数字、下划线、连字符和点")
		}
	}
	return nil
}

// ValidatePassword 校验密码强度。
func ValidatePassword(pwd string) error {
	if len([]rune(pwd)) < 10 {
		return fmt.Errorf("%w：至少 10 个字符", ErrWeakPassword)
	}
	if len(pwd) > 128 {
		return fmt.Errorf("%w：不能超过 128 个字符", ErrWeakPassword)
	}
	var hasLetter, hasDigit bool
	for _, r := range pwd {
		switch {
		case unicode.IsLetter(r):
			hasLetter = true
		case unicode.IsDigit(r):
			hasDigit = true
		}
	}
	if !hasLetter || !hasDigit {
		return fmt.Errorf("%w：需同时包含字母和数字", ErrWeakPassword)
	}
	return nil
}

// TokenFromCookieValue 计算 token 摘要，供上层复用。
func TokenFromCookieValue(token string) string { return hashToken(token) }

func newToken() (string, string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	return token, hashToken(token), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// ConstantTimeEqual 常量时间比较，避免时序侧信道。
func ConstantTimeEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// limiter 简单的滑动窗口失败计数 + 锁定。
type limiter struct {
	mu       sync.Mutex
	max      int
	window   time.Duration
	attempts map[string]*attempt
}

type attempt struct {
	count int
	first time.Time
	until time.Time
}

func newLimiter(max int, window time.Duration) *limiter {
	return &limiter{max: max, window: window, attempts: map[string]*attempt{}}
}

// Allow 判断是否允许尝试。
func (l *limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	a, ok := l.attempts[key]
	if !ok {
		return true
	}
	if now.Before(a.until) {
		return false
	}
	if now.Sub(a.first) > l.window {
		delete(l.attempts, key)
		return true
	}
	return a.count < l.max
}

// Fail 记录一次失败，超过阈值后进入指数退避锁定。
func (l *limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	a, ok := l.attempts[key]
	if !ok || now.Sub(a.first) > l.window {
		l.attempts[key] = &attempt{count: 1, first: now}
		return
	}
	a.count++
	if a.count >= l.max {
		backoff := time.Duration(1<<uint(minInt(a.count-l.max, 5))) * time.Minute
		if backoff > time.Hour {
			backoff = time.Hour
		}
		a.until = now.Add(backoff)
	}
}

// Reset 成功后清除计数。
func (l *limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.attempts, key)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
