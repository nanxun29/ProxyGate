package api

import (
	_ "embed"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"

	"proxygate/internal/apperr"
	"proxygate/internal/oplog"
	"proxygate/internal/proxy"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
)

//go:embed openapi.yaml
var openapiSpec []byte

func (s *Server) openapi(c *gin.Context) {
	c.Header("Content-Type", "application/yaml; charset=utf-8")
	c.String(http.StatusOK, string(openapiSpec))
}

func readIndex(dist fs.FS) ([]byte, error) {
	return fs.ReadFile(dist, "index.html")
}

// /* ---------------- 仪表盘 ---------------- */

func (s *Server) dashboard(c *gin.Context) {
	cfg := s.d.Config

	var baseCount, proxyTotal, proxyEnabled int64
	if err := s.d.DB.Model(&storage.BaseDomain{}).Count(&baseCount).Error; err != nil {
		fail(c, apperr.Internal("统计基础域名失败", err))
		return
	}
	if err := s.d.DB.Model(&storage.ProxyService{}).Count(&proxyTotal).Error; err != nil {
		fail(c, apperr.Internal("统计代理失败", err))
		return
	}
	if err := s.d.DB.Model(&storage.ProxyService{}).Where("enabled = ?", true).Count(&proxyEnabled).Error; err != nil {
		fail(c, apperr.Internal("统计启用代理失败", err))
		return
	}

	set, err := s.d.Settings.Get()
	if err != nil {
		fail(c, apperr.Internal("读取系统设置失败", err))
		return
	}

	var proxies []storage.ProxyService
	if err := s.d.DB.Preload("BaseDomain").Find(&proxies).Error; err != nil {
		fail(c, apperr.Internal("读取代理失败", err))
		return
	}
	var bases []storage.BaseDomain
	if err := s.d.DB.Find(&bases).Error; err != nil {
		fail(c, apperr.Internal("读取基础域名失败", err))
		return
	}
	var certs []storage.Certificate
	if err := s.d.DB.Find(&certs).Error; err != nil {
		fail(c, apperr.Internal("读取证书失败", err))
		return
	}

	baseByID := map[int64]*storage.BaseDomain{}
	for i := range bases {
		baseByID[bases[i].ID] = &bases[i]
	}
	httpsEnabled := 0
	abnormal := 0
	for i := range proxies {
		p := &proxies[i]
		mode, _ := proxy.ResolveTLSMode(p, baseByID[p.BaseDomainID], set.DefaultTLSStrategy, certs)
		if p.Enabled && mode != storage.TLSOff {
			httpsEnabled++
		}
		if p.SyncStatus == storage.SyncFailed || p.HealthStatus == storage.HealthFailed {
			abnormal++
		}
	}

	now := time.Now().UTC()
	var certValid, certExpiring, certFailed int64
	warnBefore := now.AddDate(0, 0, set.CertExpiryWarningDays)
	for i := range certs {
		crt := &certs[i]
		switch crt.Status {
		case storage.CertStatusIssued:
			certValid++
			if crt.NotAfter != nil && crt.NotAfter.Before(warnBefore) {
				certExpiring++
			}
		case storage.CertStatusFailed:
			certFailed++
		}
	}

	var recentProxies []storage.ProxyService
	_ = s.d.DB.Preload("BaseDomain").Order("id DESC").Limit(5).Find(&recentProxies).Error
	var recentLogs []storage.OperationLog
	_ = s.d.DB.Order("id DESC").Limit(10).Find(&recentLogs).Error

	manualExpiring := 0
	for i := range certs {
		crt := &certs[i]
		if crt.ChallengeMode == "manual" && crt.Status == storage.CertStatusIssued &&
			crt.NotAfter != nil && crt.NotAfter.Before(warnBefore) {
			manualExpiring++
		}
	}

	warnings := []string{}
	if manualExpiring > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"有 %d 张手动 DNS 验证的证书将在 %d 天内到期，需手动点「续期」并重新添加一次 TXT 记录",
			manualExpiring, set.CertExpiryWarningDays))
	}
	if manualExpiring > 0 {
		warnings = append(warnings, fmt.Sprintf(
			"有 %d 张手动 DNS 验证的证书将在 %d 天内到期，需手动点「续期」并重新添加一次 TXT 记录",
			manualExpiring, set.CertExpiryWarningDays))
	}
	if !cfg.ACMEPortsUsable() {
		warnings = append(warnings, "当前 HTTP/HTTPS 监听端口不是 80/443，真实 ACME 签发无法完成，仅建议用于本地调试")
	}
	if set.ACMEEmail == "" {
		warnings = append(warnings, "尚未配置 ACME 联系邮箱，建议在系统设置中填写")
	}
	engStatus := s.d.Engine.Status()
	if engStatus.LastError != "" {
		warnings = append(warnings, "最近一次代理配置加载失败："+engStatus.LastError)
	}

	ok(c, gin.H{
		"stats": gin.H{
			"baseDomains":    baseCount,
			"proxies":        proxyTotal,
			"proxiesEnabled": proxyEnabled,
			"proxiesDisabled": proxyTotal - proxyEnabled,
			"httpsEnabled":   httpsEnabled,
			"certificates":   certValid,
			"certExpiring":   certExpiring,
			"certFailed":     certFailed,
			"abnormalProxies": abnormal,
		},
		"engine":        engStatus,
		"recentProxies": recentProxies,
		"recentLogs":    recentLogs,
		"warnings":      warnings,
		"time":          now,
	})
}

// /* ---------------- 系统设置 ---------------- */

func (s *Server) getSettings(c *gin.Context) {
	set, err := s.d.Settings.Get()
	if err != nil {
		fail(c, apperr.Internal("读取系统设置失败", err))
		return
	}
	ok(c, gin.H{
		"settings": set,
		"capabilities": gin.H{
			"httpAddr":      s.d.Config.HTTPAddr,
			"httpsAddr":     s.d.Config.HTTPSAddr,
			"adminAddr":     s.d.Config.AdminAddr,
			"acmePortsOk":   s.d.Config.ACMEPortsUsable(),
			"dataDir":       s.d.Config.DataDir,
			"defaultDomain": s.d.Domains.DefaultID(),
		},
	})
}

func (s *Server) updateSettings(c *gin.Context) {
	var in settings.Settings
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	if err := s.d.Settings.Save(in); err != nil {
		fail(c, apperr.BadRequest(err.Error()))
		return
	}
	// 默认基础域名变化时同步 is_default 标记。
	if in.DefaultBaseDomainID > 0 {
		_ = s.d.Domains.SetDefault(c.Request.Context(), in.DefaultBaseDomainID)
	}
	applyErr := s.d.Engine.Apply(c.Request.Context(), "系统设置变更")
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionSettings, TargetType: "settings", Result: "success",
		Message: "更新系统设置", Error: errorText(applyErr),
		Actor: actor(c), IP: clientIP(c),
	})
	set, _ := s.d.Settings.Get()
	if applyErr != nil {
		ok(c, gin.H{"settings": set, "warning": "设置已保存，但代理配置重新加载失败：" + applyErr.Error()})
		return
	}
	ok(c, gin.H{"settings": set})
}

// /* ---------------- 系统状态 ---------------- */

func (s *Server) systemStatus(c *gin.Context) {
	cfg := s.d.Config
	paths := s.d.Paths

	dbOK := storage.Ping(s.d.DB) == nil
	dbSize := int64(0)
	if st, err := os.Stat(paths.DatabasePath); err == nil {
		dbSize = st.Size()
	}

	writable := true
	probe := filepath.Join(cfg.DataDir, ".write-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		writable = false
	} else {
		_ = os.Remove(probe)
	}

	var totalCerts, issuedCerts, failedCerts int64
	_ = s.d.DB.Model(&storage.Certificate{}).Count(&totalCerts).Error
	_ = s.d.DB.Model(&storage.Certificate{}).Where("status = ?", storage.CertStatusIssued).Count(&issuedCerts).Error
	_ = s.d.DB.Model(&storage.Certificate{}).Where("status = ?", storage.CertStatusFailed).Count(&failedCerts).Error

	set, _ := s.d.Settings.Get()
	ok(c, gin.H{
		"version":        s.d.Version,
		"startedAt":      s.d.StartedAt,
		"uptimeSeconds":  int64(time.Since(s.d.StartedAt).Seconds()),
		"engine":         s.d.Engine.Status(),
		"engineSummary":  s.d.Engine.StatusSummary(),
		"database":       gin.H{"ok": dbOK, "path": paths.DatabasePath, "sizeBytes": dbSize},
		"listeners": gin.H{
			"http":  cfg.HTTPAddr,
			"https": cfg.HTTPSAddr,
			"admin": cfg.AdminAddr,
		},
		"acme": gin.H{
			"portsUsable": cfg.ACMEPortsUsable(),
			"staging":     set.ACMEStaging,
			"provider":    set.ACMEProvider,
			"email":       set.ACMEEmail,
		},
		"certificates": gin.H{"total": totalCerts, "issued": issuedCerts, "failed": failedCerts},
		"storage": gin.H{
			"dataDir":        cfg.DataDir,
			"certificatesDir": paths.CertDir,
			"logsDir":        paths.LogsDir,
			"writable":       writable,
			"masterKeySource": cfg.MasterKeySource,
		},
		"time": time.Now().UTC(),
	})
}

// /* ---------------- 操作日志 ---------------- */

func (s *Server) listLogs(c *gin.Context) {
	q := oplog.Query{
		Action:   c.Query("action"),
		Result:   c.Query("result"),
		Keyword:  c.Query("keyword"),
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "pageSize", 20),
	}
	if from := c.Query("from"); from != "" {
		if t, err := time.Parse(time.RFC3339, from); err == nil {
			q.From = &t
		}
	}
	if to := c.Query("to"); to != "" {
		if t, err := time.Parse(time.RFC3339, to); err == nil {
			q.To = &t
		}
	}
	rows, total, err := s.d.Logs.Query(q)
	if err != nil {
		fail(c, apperr.Internal("读取操作日志失败", err))
		return
	}
	ok(c, gin.H{
		"list":     rows,
		"total":    total,
		"page":     q.Page,
		"pageSize": q.PageSize,
		"actions":  oplog.Actions(),
	})
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
