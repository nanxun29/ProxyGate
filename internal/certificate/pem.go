// Package certificate 管理证书业务元数据、手动导入与 Caddy 签发结果的同步。
package certificate

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Parsed 解析后的证书信息。
type Parsed struct {
	CertPEM     []byte
	KeyPEM      []byte
	Leaf        *x509.Certificate
	Chain       []*x509.Certificate
	SANs        []string
	NotBefore   time.Time
	NotAfter    time.Time
	Issuer      string
	Subject     string
	Serial      string
	Fingerprint string
	IsWildcard  bool
	IsSelfSigned bool
	Warnings    []string
}

// ParsePEM 解析 PEM 证书链与私钥，并做基本一致性校验。
func ParsePEM(certPEM, keyPEM []byte) (*Parsed, error) {
	certPEM = bytes.TrimSpace(certPEM)
	keyPEM = bytes.TrimSpace(keyPEM)
	if len(certPEM) == 0 {
		return nil, fmt.Errorf("证书内容不能为空")
	}
	if len(keyPEM) == 0 {
		return nil, fmt.Errorf("私钥内容不能为空")
	}

	out := &Parsed{CertPEM: certPEM, KeyPEM: keyPEM}
	rest := certPEM
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("证书链中包含非 CERTIFICATE 的 PEM 块: %s", block.Type)
		}
		c, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("解析证书失败: %w", err)
		}
		out.Chain = append(out.Chain, c)
	}
	if len(out.Chain) == 0 {
		return nil, fmt.Errorf("未找到有效的 PEM 证书，请粘贴包含 -----BEGIN CERTIFICATE----- 的内容")
	}
	out.Leaf = out.Chain[0]

	key, err := parsePrivateKey(keyPEM)
	if err != nil {
		return nil, err
	}
	if !publicKeysEqual(key.Public(), out.Leaf.PublicKey) {
		return nil, fmt.Errorf("证书与私钥不匹配，请确认使用的是同一对密钥")
	}

	out.NotBefore = out.Leaf.NotBefore
	out.NotAfter = out.Leaf.NotAfter
	out.Issuer = out.Leaf.Issuer.CommonName
	if out.Issuer == "" {
		out.Issuer = out.Leaf.Issuer.String()
	}
	out.Subject = out.Leaf.Subject.CommonName
	out.Serial = out.Leaf.SerialNumber.Text(16)
	sum := sha256.Sum256(out.Leaf.Raw)
	out.Fingerprint = hex.EncodeToString(sum[:])

	sans := append([]string{}, out.Leaf.DNSNames...)
	if len(sans) == 0 && out.Leaf.Subject.CommonName != "" {
		sans = []string{out.Leaf.Subject.CommonName}
	}
	for _, s := range sans {
		if strings.Contains(s, "*") {
			out.IsWildcard = true
		}
	}
	sort.Strings(sans)
	out.SANs = dedupeStrings(sans)

	// 校验链内签名关系（尽力而为：链不完整时不阻断导入，只给出提示）。
	if len(out.Chain) > 1 {
		ok := true
		for i := 0; i < len(out.Chain)-1; i++ {
			if err := out.Chain[i].CheckSignatureFrom(out.Chain[i+1]); err != nil {
				ok = false
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("证书链顺序或签名不正确，请按「站点证书 → 中间证书」的顺序粘贴")
		}
	} else {
		if err := out.Leaf.CheckSignature(out.Leaf.SignatureAlgorithm, out.Leaf.RawTBSCertificate, out.Leaf.Signature); err == nil {
			out.IsSelfSigned = true
			out.Warnings = append(out.Warnings, "这是自签名证书，浏览器不会信任，仅建议用于内网测试")
		} else {
			out.Warnings = append(out.Warnings, "未提供中间证书，部分客户端可能无法验证证书链")
		}
	}

	now := time.Now()
	if now.After(out.NotAfter) {
		out.Warnings = append(out.Warnings, "该证书已过期")
	}
	if now.Before(out.NotBefore) {
		out.Warnings = append(out.Warnings, "该证书尚未生效")
	}
	return out, nil
}

func parsePrivateKey(keyPEM []byte) (crypto.Signer, error) {
	rest := keyPEM
	var lastErr error
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err == nil {
				return asSigner(k)
			}
			lastErr = err
		case "RSA PRIVATE KEY":
			k, err := x509.ParsePKCS1PrivateKey(block.Bytes)
			if err == nil {
				return k, nil
			}
			lastErr = err
		case "EC PRIVATE KEY":
			k, err := x509.ParseECPrivateKey(block.Bytes)
			if err == nil {
				return k, nil
			}
			lastErr = err
		}
		// 有些导出工具不写标准类型名，继续尝试三种解析方式。
		if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
			return asSigner(k)
		}
		if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
			return k, nil
		}
		if k, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
			return k, nil
		}
	}
	if lastErr != nil {
		return nil, fmt.Errorf("解析私钥失败: %w", lastErr)
	}
	return nil, fmt.Errorf("未找到有效的 PEM 私钥，请粘贴包含 -----BEGIN PRIVATE KEY----- 的内容")
}

func asSigner(k any) (crypto.Signer, error) {
	if signer, ok := k.(crypto.Signer); ok {
		switch signer.(type) {
		case *rsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PrivateKey:
			return signer, nil
		}
	}
	return nil, fmt.Errorf("不支持的私钥类型 %T，请使用 RSA 或 ECDSA 私钥", k)
}

func publicKeysEqual(a, b any) bool {
	ab, err1 := x509.MarshalPKIXPublicKey(a)
	bb, err2 := x509.MarshalPKIXPublicKey(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}

func dedupeStrings(in []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// Covers 判断证书是否覆盖某个域名。
func (p *Parsed) Covers(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, name := range p.SANs {
		if name == host {
			return true
		}
		if strings.HasPrefix(name, "*.") && strings.HasSuffix(host, name[1:]) {
			rest := strings.TrimSuffix(host, name[1:])
			if rest != "" && !strings.Contains(rest, ".") {
				return true
			}
		}
	}
	return false
}
