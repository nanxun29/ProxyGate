package api

import (
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"proxygate/internal/auth"
	"proxygate/internal/certificate"
	"proxygate/internal/config"
	"proxygate/internal/domain"
	"proxygate/internal/dnsprovider"
	"proxygate/internal/engine"
	"proxygate/internal/oplog"
	"proxygate/internal/proxy"
	"proxygate/internal/settings"
	"proxygate/internal/storage"
	"proxygate/internal/web"
)

// Deps API 依赖的服务集合。
type Deps struct {
	DB        *gorm.DB
	Config    *config.Config
	Paths     config.Paths
	Auth      *auth.Service
	Domains   *domain.Service
	Proxies   *proxy.Service
	Certs     *certificate.Service
	DNS       *dnsprovider.Service
	Settings  *settings.Service
	Logs      *oplog.Service
	Engine    *engine.Service
	Version   map[string]string
	StartedAt time.Time
}

// Server 管理面板 HTTP 服务。
type Server struct {
	d Deps
}

// New 创建 API 服务。
func New(d Deps) *Server { return &Server{d: d} }

// Router 构建路由。
func (s *Server) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(s.securityHeaders())

	base := r.Group("/api/v1")
	base.GET("/openapi.yaml", s.openapi)

	a := base.Group("/auth")
	a.GET("/status", s.authStatus)
	a.POST("/setup", s.authSetup)
	a.POST("/login", s.requireSameOrigin(), s.authLogin)
	a.POST("/logout", s.requireAuth(), s.requireSameOrigin(), s.authLogout)
	a.GET("/me", s.requireAuth(), s.authMe)
	a.PUT("/password", s.requireAuth(), s.requireSameOrigin(), s.authChangePassword)

	sec := base.Group("", s.requireAuth(), s.requireSameOrigin())

	sec.GET("/dashboard", s.dashboard)

	sec.GET("/domains", s.listDomains)
	sec.POST("/domains", s.createDomain)
	sec.PUT("/domains/:id", s.updateDomain)
	sec.DELETE("/domains/:id", s.deleteDomain)
	sec.POST("/domains/:id/check", s.checkDomain)
	sec.POST("/domains/:id/default", s.setDefaultDomain)

	sec.GET("/proxies", s.listProxies)
	sec.POST("/proxies", s.createProxy)
	sec.POST("/proxies/generate-subdomain", s.generateSubdomain)
	sec.POST("/proxies/batch", s.batchProxies)
	sec.POST("/proxies/reload", s.reloadProxies)
	sec.GET("/proxies/:id", s.getProxy)
	sec.PUT("/proxies/:id", s.updateProxy)
	sec.DELETE("/proxies/:id", s.deleteProxy)
	sec.POST("/proxies/:id/enable", s.enableProxy)
	sec.POST("/proxies/:id/disable", s.disableProxy)
	sec.POST("/proxies/:id/test", s.testProxy)
	sec.GET("/proxies/:id/certificate", s.proxyCertificate)

	sec.GET("/certificates", s.listCertificates)
	sec.GET("/certificates/:id", s.getCertificate)
	sec.POST("/certificates/request", s.requestCertificate)
	sec.POST("/certificates/import", s.importCertificate)
	sec.PUT("/certificates/:id", s.replaceCertificate)
	sec.DELETE("/certificates/:id", s.deleteCertificate)
	sec.POST("/certificates/:id/retry", s.retryCertificate)
	sec.POST("/certificates/:id/confirm-dns", s.confirmCertificateDNS)
	sec.POST("/certificates/:id/renew", s.renewCertificate)
	sec.GET("/certificates/:id/proxies", s.certificateProxies)
	sec.GET("/certificates/:id/pem", s.certificatePEM)

	sec.GET("/dns-providers", s.listDNSProviders)
	sec.POST("/dns-providers", s.createDNSProvider)
	sec.PUT("/dns-providers/:id", s.updateDNSProvider)
	sec.DELETE("/dns-providers/:id", s.deleteDNSProvider)
	sec.POST("/dns-providers/:id/test", s.testDNSProvider)

	sec.GET("/settings", s.getSettings)
	sec.PUT("/settings", s.updateSettings)
	sec.GET("/system/status", s.systemStatus)
	sec.GET("/logs", s.listLogs)

	s.mountSPA(r)
	return r
}

// securityHeaders 设置基础安全响应头。
func (s *Server) securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if strings.HasPrefix(c.Request.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		c.Next()
	}
}

const (
	ctxUser  = "pg.user"
	ctxToken = "pg.token"
)

// requireAuth 校验会话，未认证请求返回 401。
func (s *Server) requireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, _ := c.Cookie(auth.CookieName)
		if token == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, Response{Code: 40100, Message: "未登录或会话已过期"})
			return
		}
		user, err := s.d.Auth.Validate(token)
		if err != nil {
			clearSessionCookie(c)
			c.AbortWithStatusJSON(http.StatusUnauthorized, Response{Code: 40100, Message: "未登录或会话已过期"})
			return
		}
		c.Set(ctxUser, user)
		c.Set(ctxToken, token)
		c.Next()
	}
}

// requireSameOrigin 防御 CSRF：变更请求必须来自同源页面，并携带自定义头。
func (s *Server) requireSameOrigin() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			c.Next()
			return
		}
		if c.GetHeader("X-Requested-With") != "ProxyGate" {
			c.AbortWithStatusJSON(http.StatusForbidden, Response{Code: 40310, Message: "请求缺少必要的安全校验头"})
			return
		}
		origin := c.GetHeader("Origin")
		if origin != "" {
			if !sameHost(origin, c.Request.Host) {
				c.AbortWithStatusJSON(http.StatusForbidden, Response{Code: 40311, Message: "跨站请求已被拒绝"})
				return
			}
		} else if ref := c.GetHeader("Referer"); ref != "" {
			if !sameHost(ref, c.Request.Host) {
				c.AbortWithStatusJSON(http.StatusForbidden, Response{Code: 40311, Message: "跨站请求已被拒绝"})
				return
			}
		}
		c.Next()
	}
}

// sameHost 判断给定 URL 的 host 是否与请求 host 一致。
func sameHost(raw, host string) bool {
	trimmed := raw
	if i := strings.Index(trimmed, "://"); i >= 0 {
		trimmed = trimmed[i+3:]
	}
	if i := strings.IndexAny(trimmed, "/?#"); i >= 0 {
		trimmed = trimmed[:i]
	}
	return strings.EqualFold(trimmed, host)
}

func clearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     auth.CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// mountSPA 挂载内嵌前端资源，未匹配路径回退到 index.html。
func (s *Server) mountSPA(r *gin.Engine) {
	dist, err := web.Dist()
	if err != nil {
		slog.Error("加载内嵌前端资源失败", "error", err)
		return
	}
	fileServer := http.FileServer(http.FS(dist))
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api/") {
			c.JSON(http.StatusNotFound, Response{Code: 40400, Message: "接口不存在"})
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.Status(http.StatusMethodNotAllowed)
			return
		}
		clean := path.Clean(strings.TrimPrefix(p, "/"))
		if clean != "." && clean != "" {
			if f, err := dist.Open(clean); err == nil {
				_ = f.Close()
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
		}
		index, err := readIndex(dist)
		if err != nil {
			c.String(http.StatusOK, "前端资源缺失，请先构建前端（make web）")
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	})
}

func logError(c *gin.Context, err error) {
	slog.Error("接口处理失败",
		"path", c.Request.URL.Path,
		"method", c.Request.Method,
		"error", err.Error(),
	)
}

// currentUser 返回当前登录用户。
func currentUser(c *gin.Context) *storage.User {
	if v, ok := c.Get(ctxUser); ok {
		if u, ok := v.(*storage.User); ok {
			return u
		}
	}
	return nil
}

// actor 返回操作人名称。
func actor(c *gin.Context) string {
	if u := currentUser(c); u != nil {
		return u.Username
	}
	return "unknown"
}

func clientIP(c *gin.Context) string {
	return c.ClientIP()
}
