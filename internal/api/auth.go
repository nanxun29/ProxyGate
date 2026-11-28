package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"proxygate/internal/apperr"
	"proxygate/internal/auth"
	"proxygate/internal/oplog"
)

func (s *Server) authStatus(c *gin.Context) {
	initialized, err := s.d.Auth.Initialized()
	if err != nil {
		fail(c, apperr.Internal("检查初始化状态失败", err))
		return
	}
	set, err := s.d.Settings.Get()
	if err != nil {
		fail(c, apperr.Internal("读取系统设置失败", err))
		return
	}
	ok(c, gin.H{
		"initialized": initialized,
		"systemName":  set.SystemName,
		"version":     s.d.Version["version"],
	})
}

type setupReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (s *Server) authSetup(c *gin.Context) {
	var req setupReq
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "请填写用户名与密码")
		return
	}
	user, err := s.d.Auth.Setup(req.Username, req.Password)
	if err != nil {
		if errors.Is(err, auth.ErrAlreadyInitialized) {
			fail(c, apperr.Conflict("系统已完成初始化，请直接登录"))
			return
		}
		if errors.Is(err, auth.ErrWeakPassword) {
			fail(c, apperr.BadRequest(err.Error()))
			return
		}
		fail(c, apperr.BadRequest(err.Error()))
		return
	}
	_, token, expires, err := s.d.Auth.Login(req.Username, req.Password, clientIP(c), c.Request.UserAgent())
	if err != nil {
		fail(c, apperr.Internal("创建会话失败", err))
		return
	}
	setSessionCookie(c, token, expires)
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionSetup, TargetType: "user", TargetID: itoa(user.ID),
		TargetName: user.Username, Result: "success", Message: "初始化管理员账号",
		Actor: user.Username, IP: clientIP(c),
	})
	created(c, gin.H{"id": user.ID, "username": user.Username})
}

type loginReq struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

func (s *Server) authLogin(c *gin.Context) {
	var req loginReq
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "请填写用户名与密码")
		return
	}
	user, token, expires, err := s.d.Auth.Login(req.Username, req.Password, clientIP(c), c.Request.UserAgent())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrTooManyAttempts):
			s.d.Logs.Write(oplog.Entry{
				Action: oplog.ActionLoginFailed, TargetType: "user", TargetName: req.Username,
				Result: "failure", Error: "尝试次数过多", Actor: req.Username, IP: clientIP(c),
			})
			fail(c, apperr.TooMany("登录尝试次数过多，请稍后再试"))
		case errors.Is(err, auth.ErrNotInitialized):
			fail(c, apperr.BadRequest("系统尚未初始化管理员"))
		case errors.Is(err, auth.ErrInvalidCredentials):
			s.d.Logs.Write(oplog.Entry{
				Action: oplog.ActionLoginFailed, TargetType: "user", TargetName: req.Username,
				Result: "failure", Error: "用户名或密码错误", Actor: req.Username, IP: clientIP(c),
			})
			fail(c, apperr.Unauthorized("用户名或密码错误"))
		default:
			fail(c, apperr.Internal("登录失败", err))
		}
		return
	}
	setSessionCookie(c, token, expires)
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionLogin, TargetType: "user", TargetID: itoa(user.ID),
		TargetName: user.Username, Result: "success", Message: "登录成功",
		Actor: user.Username, IP: clientIP(c),
	})
	ok(c, gin.H{"id": user.ID, "username": user.Username})
}

func (s *Server) authLogout(c *gin.Context) {
	token, _ := c.Get(ctxToken)
	if t, ok := token.(string); ok {
		_ = s.d.Auth.Logout(t)
	}
	clearSessionCookie(c)
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionLogout, TargetType: "user", TargetName: actor(c),
		Result: "success", Actor: actor(c), IP: clientIP(c),
	})
	ok(c, gin.H{"ok": true})
}

func (s *Server) authMe(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		fail(c, apperr.Unauthorized("未登录"))
		return
	}
	set, _ := s.d.Settings.Get()
	ok(c, gin.H{
		"id":          u.ID,
		"username":    u.Username,
		"lastLoginAt": u.LastLoginAt,
		"systemName":  set.SystemName,
		"version":     s.d.Version["version"],
	})
}

type passwordReq struct {
	OldPassword string `json:"oldPassword" binding:"required"`
	NewPassword string `json:"newPassword" binding:"required"`
}

func (s *Server) authChangePassword(c *gin.Context) {
	var req passwordReq
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "请填写当前密码与新密码")
		return
	}
	u := currentUser(c)
	token, _ := c.Get(ctxToken)
	keep, _ := token.(string)
	if err := s.d.Auth.ChangePassword(u.ID, req.OldPassword, req.NewPassword, keep); err != nil {
		if errors.Is(err, auth.ErrPasswordMismatch) {
			fail(c, apperr.BadRequest("当前密码不正确"))
			return
		}
		if errors.Is(err, auth.ErrWeakPassword) {
			fail(c, apperr.BadRequest(err.Error()))
			return
		}
		fail(c, apperr.BadRequest(err.Error()))
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionPasswordChange, TargetType: "user", TargetID: itoa(u.ID),
		TargetName: u.Username, Result: "success", Message: "修改管理员密码",
		Actor: u.Username, IP: clientIP(c),
	})
	ok(c, gin.H{"ok": true})
}

func setSessionCookie(c *gin.Context, token string, expires time.Time) {
	secure := c.Request.TLS != nil || strings.EqualFold(c.GetHeader("X-Forwarded-Proto"), "https")
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     auth.CookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}
