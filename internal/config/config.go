// Package config 处理启动级配置。
//
// 监听地址、数据目录、主密钥等属于启动级设置，只能通过启动参数或环境变量指定，
// 不允许在 Web 面板中修改，避免误配置导致系统无法访问。
package config

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config 启动配置。
type Config struct {
	DataDir    string `json:"dataDir"`
	HTTPAddr   string `json:"httpAddr"`
	HTTPSAddr  string `json:"httpsAddr"`
	AdminAddr  string `json:"adminAddr"`
	LogLevel   string `json:"logLevel"`
	MasterKey  []byte `json:"-"`
	MasterKeySource string `json:"masterKeySource"`
	// ACMEStaging 为启动级兜底开关，面板中的设置优先。
	ACMEStaging bool `json:"acmeStaging"`
}

// Paths 派生出的持久化路径。
type Paths struct {
	DataDir      string
	DatabaseDir  string
	DatabasePath string
	CertDir      string
	CaddyDir     string
	ImportedDir  string
	SecretsDir   string
	LogsDir      string
	ConfigDir    string
	MasterKeyFile string
	StartupFile  string
	LastGoodFile string
}

// Paths 返回持久化目录结构。
func (c *Config) Paths() Paths {
	data := c.DataDir
	p := Paths{
		DataDir:      data,
		DatabaseDir:  filepath.Join(data, "database"),
		DatabasePath: filepath.Join(data, "database", "proxygate.db"),
		// Caddy 的 storage root：内部会产生 certificates/、acme/、ocsp/ 三类键。
		CertDir:     filepath.Join(data, "certificates"),
		CaddyDir:    filepath.Join(data, "certificates"),
		ImportedDir: filepath.Join(data, "certificates", "manual"),
		SecretsDir:  filepath.Join(data, "secrets"),
		LogsDir:     filepath.Join(data, "logs"),
		ConfigDir:   filepath.Join(data, "config"),
		MasterKeyFile: filepath.Join(data, "secrets", "master.key"),
		StartupFile:  filepath.Join(data, "config", "startup.json"),
		LastGoodFile: filepath.Join(data, "config", "last-good-caddy.json"),
	}
	return p
}

// MustPrepareDirs 创建并收紧持久化目录权限。
func (c *Config) MustPrepareDirs() (Paths, error) {
	p := c.Paths()
	for _, dir := range []string{
		p.DataDir, p.DatabaseDir, p.CertDir, p.ImportedDir,
		p.SecretsDir, p.LogsDir, p.ConfigDir,
	} {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return p, fmt.Errorf("创建目录 %s 失败: %w", dir, err)
		}
	}
	for _, dir := range []string{p.SecretsDir, p.DatabaseDir} {
		_ = os.Chmod(dir, 0o700)
	}
	return p, nil
}

// Load 解析启动参数与环境变量。优先级：命令行参数 > 环境变量 > 默认值。
func Load(args []string) (*Config, error) {
	fs := flag.NewFlagSet("proxygate", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	dataDir := fs.String("data-dir", envOr("PROXYGATE_DATA_DIR", "./data"), "持久化数据目录")
	httpAddr := fs.String("http-addr", envOr("PROXYGATE_HTTP_ADDR", "0.0.0.0:80"), "HTTP 代理监听地址（ACME HTTP-01 需要 80 端口）")
	httpsAddr := fs.String("https-addr", envOr("PROXYGATE_HTTPS_ADDR", "0.0.0.0:443"), "HTTPS 代理监听地址")
	adminAddr := fs.String("admin-addr", envOr("PROXYGATE_ADMIN_ADDR", "0.0.0.0:8080"), "管理面板监听地址（默认对外监听，可用防火墙限制来源）")
	logLevel := fs.String("log-level", envOr("PROXYGATE_LOG_LEVEL", "info"), "日志级别：debug/info/warn/error")
	masterKeyFile := fs.String("master-key-file", envOr("PROXYGATE_MASTER_KEY_FILE", ""), "加密主密钥文件路径，默认 data/secrets/master.key")
	acmeStaging := fs.Bool("acme-staging", envBool("PROXYGATE_ACME_STAGING", false), "强制使用 ACME 测试环境（面板设置优先）")
	showVersion := fs.Bool("version", false, "输出版本信息后退出")

	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if *showVersion {
		return nil, ErrShowVersion
	}

	cfg := &Config{
		DataDir:     *dataDir,
		HTTPAddr:    *httpAddr,
		HTTPSAddr:   *httpsAddr,
		AdminAddr:   *adminAddr,
		LogLevel:    strings.ToLower(*logLevel),
		ACMEStaging: *acmeStaging,
	}
	if _, err := parseAddr(cfg.HTTPAddr); err != nil {
		return nil, fmt.Errorf("http-addr 无效: %w", err)
	}
	if _, err := parseAddr(cfg.HTTPSAddr); err != nil {
		return nil, fmt.Errorf("https-addr 无效: %w", err)
	}
	if _, err := parseAddr(cfg.AdminAddr); err != nil {
		return nil, fmt.Errorf("admin-addr 无效: %w", err)
	}
	hp, _ := parseAddr(cfg.HTTPAddr)
	sp, _ := parseAddr(cfg.HTTPSAddr)
	ap, _ := parseAddr(cfg.AdminAddr)
	if hp == sp || hp == ap || sp == ap {
		return nil, fmt.Errorf("HTTP/HTTPS/管理端口不能相同: %d, %d, %d", hp, sp, ap)
	}

	paths, err := cfg.MustPrepareDirs()
	if err != nil {
		return nil, err
	}

	keyFile := *masterKeyFile
	if keyFile == "" {
		keyFile = paths.MasterKeyFile
	}
	key, source, err := loadMasterKey(keyFile)
	if err != nil {
		return nil, err
	}
	cfg.MasterKey = key
	cfg.MasterKeySource = source

	// 记录启动配置快照，便于排查问题（不包含任何密钥）。
	snapshot := map[string]any{
		"dataDir": cfg.DataDir, "httpAddr": cfg.HTTPAddr, "httpsAddr": cfg.HTTPSAddr,
		"adminAddr": cfg.AdminAddr, "logLevel": cfg.LogLevel,
		"acmeStaging": cfg.ACMEStaging, "masterKeySource": source,
	}
	if b, err := json.MarshalIndent(snapshot, "", "  "); err == nil {
		_ = os.WriteFile(paths.StartupFile, b, 0o600)
	}
	return cfg, nil
}

// ErrShowVersion 表示只需输出版本信息。
var ErrShowVersion = fmt.Errorf("show version")

// AdminExposed 判断管理面板是否对外监听（非回环地址）。
func (c *Config) AdminExposed() bool {
	host, _, err := net.SplitHostPort(c.AdminAddr)
	if err != nil {
		return false
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return true // 绑定到具体主机名，视为对外
	}
	return !ip.IsLoopback()
}

// HTTPPort/HTTPSPort 返回监听端口。
func (c *Config) HTTPPort() int { p, _ := parseAddr(c.HTTPAddr); return p }
func (c *Config) HTTPSPort() int { p, _ := parseAddr(c.HTTPSAddr); return p }
func (c *Config) AdminPort() int { p, _ := parseAddr(c.AdminAddr); return p }

// ACMEPortsUsable 判断当前端口是否满足真实 ACME 签发条件。
func (c *Config) ACMEPortsUsable() bool {
	return c.HTTPPort() == 80 && c.HTTPSPort() == 443
}

func parseAddr(addr string) (int, error) {
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("端口无效: %s", portStr)
	}
	return port, nil
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envBool(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// loadMasterKey 读取或生成 32 字节加密主密钥。
//
// 主密钥与密文分离存放：密文在 SQLite，主密钥在独立文件（0600）或环境变量中。
func loadMasterKey(path string) ([]byte, string, error) {
	if raw := strings.TrimSpace(os.Getenv("PROXYGATE_MASTER_KEY")); raw != "" {
		key, err := decodeKey(raw)
		if err != nil {
			return nil, "", fmt.Errorf("PROXYGATE_MASTER_KEY 无效: %w", err)
		}
		return key, "env", nil
	}

	if b, err := os.ReadFile(path); err == nil {
		key, err := decodeKey(strings.TrimSpace(string(b)))
		if err != nil {
			return nil, "", fmt.Errorf("主密钥文件 %s 格式无效: %w", path, err)
		}
		return key, "file:" + path, nil
	} else if !os.IsNotExist(err) {
		return nil, "", fmt.Errorf("读取主密钥文件失败: %w", err)
	}

	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, "", fmt.Errorf("生成主密钥失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, "", err
	}
	enc := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(path, []byte(enc+"\n"), 0o600); err != nil {
		return nil, "", fmt.Errorf("写入主密钥文件失败: %w", err)
	}
	return key, "generated:" + path, nil
}

func decodeKey(raw string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, fmt.Errorf("需要 32 字节密钥（base64 或 hex 编码）")
}
