package api

import (
	"github.com/gin-gonic/gin"

	"proxygate/internal/apperr"
	"proxygate/internal/certificate"
	"proxygate/internal/dnsprovider"
	"proxygate/internal/oplog"
)

// /* ---------------- 证书 ---------------- */

func (s *Server) listCertificates(c *gin.Context) {
	q := certificate.ListQuery{
		Type:     c.Query("type"),
		Status:   c.Query("status"),
		Keyword:  c.Query("keyword"),
		Page:     queryInt(c, "page", 1),
		PageSize: queryInt(c, "pageSize", 20),
	}
	rows, total, err := s.d.Certs.List(q)
	if err != nil {
		fail(c, err)
		return
	}
	set, _ := s.d.Settings.Get()
	ok(c, gin.H{
		"list":        rows,
		"total":       total,
		"page":        q.Page,
		"pageSize":    q.PageSize,
		"warningDays": set.CertExpiryWarningDays,
	})
}

func (s *Server) getCertificate(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Certs.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, row)
}

func (s *Server) requestCertificate(c *gin.Context) {
	var in certificate.RequestInput
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Certs.Request(c.Request.Context(), in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertRequest, TargetType: "certificate", TargetID: itoa(row.ID),
		TargetName: row.PrimaryDomain, Result: "success",
		Message: "提交证书申请（" + row.Type + "），签发由内置代理引擎异步完成",
		Actor: actor(c), IP: clientIP(c),
	})
	created(c, row)
}

func (s *Server) importCertificate(c *gin.Context) {
	var in certificate.ImportInput
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Certs.Import(c.Request.Context(), in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertImport, TargetType: "certificate", TargetID: itoa(row.ID),
		TargetName: row.Name, Result: "success", Message: "导入手动证书",
		Actor: actor(c), IP: clientIP(c),
	})
	created(c, row)
}

func (s *Server) replaceCertificate(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	var in struct {
		CertPEM string `json:"certPem"`
		KeyPEM  string `json:"keyPem"`
		Remark  string `json:"remark"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.Certs.Replace(c.Request.Context(), id, in.CertPEM, in.KeyPEM, in.Remark)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertImport, TargetType: "certificate", TargetID: itoa(id),
		TargetName: row.Name, Result: "success", Message: "替换证书内容",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) deleteCertificate(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Certs.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	if err := s.d.Certs.Delete(c.Request.Context(), id); err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertDelete, TargetType: "certificate", TargetID: itoa(id),
		TargetName: row.Name, Result: "success", Message: "删除证书",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, gin.H{"ok": true})
}

func (s *Server) retryCertificate(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Certs.Retry(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertRetry, TargetType: "certificate", TargetID: itoa(id),
		TargetName: row.PrimaryDomain, Result: "success", Message: "重试证书申请",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

// renewCertificate 手动续期「手动 DNS 验证」方式的证书。
func (s *Server) renewCertificate(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Certs.Renew(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertRetry, TargetType: "certificate", TargetID: itoa(id),
		TargetName: row.PrimaryDomain, Result: "success", Message: "发起手动续期",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

// confirmCertificateDNS 用户确认已添加 TXT 记录，放行 ACME 验证。
func (s *Server) confirmCertificateDNS(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.Certs.ConfirmDNS(c.Request.Context(), id)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionCertRequest, TargetType: "certificate", TargetID: itoa(id),
		TargetName: row.PrimaryDomain, Result: "success",
		Message: "已确认 DNS 记录，开始验证",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) certificateProxies(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	rows, err := s.d.Certs.ProxiesUsing(id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"list": rows})
}

func (s *Server) certificatePEM(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	pemText, err := s.d.Certs.PEM(id)
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"pem": pemText})
}

// /* ---------------- DNS Provider ---------------- */

func (s *Server) listDNSProviders(c *gin.Context) {
	rows, err := s.d.DNS.List()
	if err != nil {
		fail(c, err)
		return
	}
	// 只返回脱敏信息，绝不返回凭据。
	ok(c, gin.H{"list": rows})
}

func (s *Server) createDNSProvider(c *gin.Context) {
	var in dnsprovider.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.DNS.Create(in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDNSProvider, TargetType: "dns_provider", TargetID: itoa(row.ID),
		TargetName: row.Name, Result: "success", Message: "新增 DNS Provider（凭据已加密存储）",
		Actor: actor(c), IP: clientIP(c),
	})
	created(c, row)
}

func (s *Server) updateDNSProvider(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	var in dnsprovider.Input
	if err := c.ShouldBindJSON(&in); err != nil {
		badRequest(c, "请求参数格式不正确")
		return
	}
	row, err := s.d.DNS.Update(id, in)
	if err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDNSProvider, TargetType: "dns_provider", TargetID: itoa(id),
		TargetName: row.Name, Result: "success", Message: "修改 DNS Provider",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, row)
}

func (s *Server) deleteDNSProvider(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	row, err := s.d.DNS.Get(id)
	if err != nil {
		fail(c, err)
		return
	}
	if err := s.d.DNS.Delete(id); err != nil {
		fail(c, err)
		return
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDNSProvider, TargetType: "dns_provider", TargetID: itoa(id),
		TargetName: row.Name, Result: "success", Message: "删除 DNS Provider",
		Actor: actor(c), IP: clientIP(c),
	})
	ok(c, gin.H{"ok": true})
}

func (s *Server) testDNSProvider(c *gin.Context) {
	id, valid := idParam(c)
	if !valid {
		return
	}
	var in struct {
		Domain string `json:"domain"`
	}
	_ = c.ShouldBindJSON(&in)
	if in.Domain == "" {
		set, err := s.d.Settings.Get()
		if err == nil && set.DefaultBaseDomainID > 0 {
			if d, derr := s.d.Domains.Get(set.DefaultBaseDomainID); derr == nil {
				in.Domain = d.Domain
			}
		}
	}
	count, err := s.d.DNS.Test(c.Request.Context(), id, in.Domain)
	result := "success"
	errMsg := ""
	if err != nil {
		result = "failure"
		errMsg = err.Error()
	}
	s.d.Logs.Write(oplog.Entry{
		Action: oplog.ActionDNSTest, TargetType: "dns_provider", TargetID: itoa(id),
		Result: result, Message: "检测 DNS Provider 可用性", Error: errMsg,
		Actor: actor(c), IP: clientIP(c),
	})
	if err != nil {
		fail(c, err)
		return
	}
	ok(c, gin.H{"recordCount": count})
}

var _ = apperr.BadRequest
