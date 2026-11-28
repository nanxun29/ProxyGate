package api

import (
	"strconv"

	"github.com/gin-gonic/gin"

	"proxygate/internal/apperr"
	"proxygate/internal/certificate"
	"proxygate/internal/domain"
	"proxygate/internal/oplog"
	"proxygate/internal/proxy"
	"proxygate/internal/storage"
)

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

// /* ---------------- 基础域名 ---------------- */

func (s *Server) listDomains(c *gin.Context) {
	rows, err := s.d.Domains.List()
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{
		"list":      rows,
		"defaultId": s.d.Domains.DefaultID(),
	})
}

func (s *Server) createDomain(c *gin.Context) {
	var in domain.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Domains.Create(c.Request.Context(), in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDomainCreate, TargetType: "base_domain", TargetID: itoa(row.ID),
		TargetName: row.Domain, Result: "success", Message: "新增基础域名",
		Actor: actor(c), IP: clientIP(c),
	})
	created(c, row)
}

func (s *Server) updateDomain(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	var in domain.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Domains.Update(c.Request.Context(), id, in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDomainUpdate, TargetType: "base_domain", TargetID: itoa(row.ID),
		TargetName: row.Domain, Result: "success", Message: "修改基础域名",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) deleteDomain(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Domains.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	if err := s.d.Domains.Delete(c.Request.Context(), id); err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDomainDelete, TargetType: "base_domain", TargetID: itoa(id),
		TargetName: row.Domain, Result: "success", Message: "删除基础域名",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, gin.H{"ok": true})
}

func (s *Server) checkDomain(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Domains.Check(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDomainCheck, TargetType: "base_domain", TargetID: itoa(id),
		TargetName: row.Domain, Result: "success", Message: row.DNSDetail,
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) setDefaultDomain(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	if err := s.d.Domains.SetDefault(c.Request.Context(), id); err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"ok": true})
}

// /* ---------------- 反向代理 ---------------- */

func (s *Server) listProxies(c *gin.Context) {
	q := proxy.ListQuery{
		Keyword:      c.Query("keyword"),
		BaseDomainID: queryInt64(c, "baseDomainId", 0),
		Enabled:      queryBoolPtr(c, "enabled"),
		TLSMode:      c.Query("tlsMode"),
		SyncStatus:   c.Query("syncStatus"),
		HealthStatus: c.Query("healthStatus"),
		Page:         queryInt(c, "page", 1),
		PageSize:     queryInt(c, "pageSize", 20),
		SortBy:       c.Query("sortBy"),
		SortOrder:    c.Query("sortOrder"),
	}
	rows, total, err := s.d.Proxies.List(q)
	if err != nil {
		fail(c, err)
		return
	}
	okPage(c, rows, total, q.Page, q.PageSize)
}

func (s *Server) getProxy(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Proxies.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, row)
}

func (s *Server) createProxy(c *gin.Context) {
	var in proxy.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Proxies.Create(c.Request.Context(), in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionProxyCreate, TargetType: "proxy", TargetID: itoa(row.ID),
		TargetName: row.FullDomain, Result: "success",
		Message: "新增代理 -> " + row.TargetScheme + "://" + row.TargetHost + ":" + strconv.Itoa(row.TargetPort),
		Actor: actor(c), IP: clientIP(c),
	})
	created(c, row)
}

func (s *Server) updateProxy(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	var in proxy.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Proxies.Update(c.Request.Context(), id, in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionProxyUpdate, TargetType: "proxy", TargetID: itoa(row.ID),
		TargetName: row.FullDomain, Result: "success",
		Message: "修改代理 -> " + row.TargetScheme + "://" + row.TargetHost + ":" + strconv.Itoa(row.TargetPort),
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) deleteProxy(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Proxies.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	if err := s.d.Proxies.Delete(c.Request.Context(), id); err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionProxyDelete, TargetType: "proxy", TargetID: itoa(id),
		TargetName: row.FullDomain, Result: "success", Message: "删除代理",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, gin.H{"ok": true})
}

func (s *Server) enableProxy(c *gin.Context)   { s.toggleProxy(c, true) }
func (s *Server) disableProxy(c *gin.Context)  { s.toggleProxy(c, false) }

func (s *Server) toggleProxy(c *gin.Context, enabled bool) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Proxies.SetEnabled(c.Request.Context(), id, enabled)
	if err != nil {
		fail(c, err)
		return
	}
	action := oplog.ActionProxyDisable
	msg := "禁用代理"
	if enabled {
		action = oplog.ActionProxyEnable
		msg = "启用代理"
	}
	s.d.Logs.Write(oplog.Entry{
		Action: action, TargetType: "proxy", TargetID: itoa(id),
		TargetName: row.FullDomain, Result: "success", Message: msg,
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) testProxy(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Proxies.TestHealth(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionProxyTest, TargetType: "proxy", TargetID: itoa(id),
		TargetName: row.FullDomain, Result: row.HealthStatus,
		Message: "连通性检测", Error: row.HealthError,
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) batchProxies(c *gin.Context) {
	var req struct {
		IDs []int64 `json:"ids"`
		Op  string  `json:"op"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	n, err := s.d.Proxies.Batch(c.Request.Context(), req.IDs, req.Op)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionProxyUpdate, TargetType: "proxy", Result: "success",
		Message: "批量操作 " + req.Op + "，影响 " + strconv.Itoa(n) + " 条",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, gin.H{"affected": n})
}

func (s *Server) reloadProxies(c *gin.Context) {
	err := s.d.Engine.Apply(c.Request.Context(), "手动重新加载代理配置")
	result := "success"
	errMsg := ""
	if err != nil {
		result = "failure"
		errMsg = err.Error()
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionProxyReload, TargetType: "engine", Result: result,
		Message: "重新加载代理配置", Error: errMsg, Actor: actor(c), IP: clientIP(c),
	})
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, s.d.Engine.Status())
}

func (s *Server) generateSubdomain(c *gin.Context) {
	var req struct {
		BaseDomainID  int64  `json:"baseDomainId"`
		Mode          string `json:"mode"`
		Name          string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	id := req.BaseDomainID
	if id == 0 {
		id = s.d.Domains.DefaultID()
	}
	res, err := s.d.Proxies.GenerateSubdomain(id, req.Mode, req.Name)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, res)
}

// proxyCertificate 返回代理实际使用的证书信息。
func (s *Server) proxyCertificate(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	p, err := s.d.Proxies.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	if p.BaseDomain == nil {
		ok(c, gin.H{"tlsMode": storage.TLSOff, "certificate": nil})
		return
	}
	set, err := s.d.Settings.Get()
	if err != nil {
		fail(c, apperr.Internal("读取系统设置失败", err))
		return
	}
	certs, total, err := s.d.Certs.List(certificate.ListQuery{Page: 1, PageSize: 200})
	if err != nil {
		fail(c, err)
		return
	}
	_ = total
	mode, certID := proxy.ResolveTLSMode(p, p.BaseDomain, set.DefaultTLSStrategy, certs)
	var cert *storage.Certificate
	if certID > 0 {
		for i := range certs {
			if certs[i].ID == certID {
				cert = &certs[i]
				break
			}
		}
	} else if mode == storage.TLSAuto {
		for i := range certs {
			if certs[i].PrimaryDomain == p.FullDomain {
				cert = &certs[i]
				break
			}
		}
	}
	ok(c, gin.H{"tlsMode": mode, "certificate": cert})
}
