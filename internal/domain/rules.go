// Package domain 负责基础域名与子域名规则。
package domain

import (
	"crypto/rand"
	"fmt"
	"strings"

	"proxygate/internal/storage"
)

// randomAlphabet 排除易混淆字符（l/o/0/1），降低人工抄写错误。
const randomAlphabet = "abcdefghijkmnpqrstuvwxyz23456789"

// MaxLabelLen 单个 DNS 标签最大长度（字节）。
const MaxLabelLen = 63

// NormalizeDomain 规范化域名：去空格、去末尾点、转小写。
func NormalizeDomain(in string) string {
	d := strings.TrimSpace(strings.ToLower(in))
	d = strings.TrimSuffix(d, ".")
	d = strings.TrimPrefix(d, "*.")
	return d
}

// ValidateBaseDomain 校验基础域名，不接受通配符与端口。
func ValidateBaseDomain(in string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(in))
	raw = strings.TrimSuffix(raw, ".")
	// 允许用户直接粘贴 *.a.domain.com，系统会自动按泛域名方式处理。
	if strings.Contains(raw, "*") && !strings.HasPrefix(raw, "*.") {
		return "", fmt.Errorf("基础域名中的通配符只能出现在最左侧，例如 *.a.domain.com")
	}
	d := strings.TrimPrefix(raw, "*.")
	if d == "" {
		return "", fmt.Errorf("基础域名不能为空")
	}
	if strings.ContainsAny(d, "/:@ ") {
		return "", fmt.Errorf("基础域名不能包含协议、端口或路径")
	}
	if len(d) > 253 {
		return "", fmt.Errorf("域名长度不能超过 253 个字符")
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return "", fmt.Errorf("请填写完整域名，例如 a.domain.com")
	}
	for _, label := range labels {
		if err := validateLabel(label); err != nil {
			return "", err
		}
	}
	// 顶级域必须是字母。
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return "", fmt.Errorf("顶级域名不合法")
	}
	for _, r := range tld {
		if r < 'a' || r > 'z' {
			return "", fmt.Errorf("顶级域名只能包含字母")
		}
	}
	return d, nil
}

// ValidateSubdomain 校验子域名前缀（单个 DNS 标签）。
// ApexLabel 表示“基础域名本身”，即把某个站点绑到根域（r.nxsir.cn）。
// 泛解析 *.r.nxsir.cn 不覆盖根域，因此根域需要单独创建代理并单独签发证书。
const ApexLabel = "@"

// IsApex 判断是否为根域标记。
func IsApex(sub string) bool {
	return strings.EqualFold(strings.TrimSpace(sub), ApexLabel)
}

func ValidateSubdomain(sub string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(sub))
	if s == ApexLabel {
		return ApexLabel, nil
	}
	if s == "" {
		return "", fmt.Errorf("子域名不能为空")
	}
	if len(s) > MaxLabelLen {
		return "", fmt.Errorf("子域名不能超过 %d 个字符", MaxLabelLen)
	}
	if err := validateLabel(s); err != nil {
		return "", err
	}
	return s, nil
}

func validateLabel(label string) error {
	if label == "" {
		return fmt.Errorf("域名中存在空的标签")
	}
	if len(label) > MaxLabelLen {
		return fmt.Errorf("域名标签 %q 超过 %d 个字符", label, MaxLabelLen)
	}
	if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
		return fmt.Errorf("域名标签 %q 不能以连字符开头或结尾", label)
	}
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return fmt.Errorf("域名标签 %q 只能包含英文字母、数字和连字符", label)
	}
	return nil
}

// Slugify 将应用名称转换为合法的 DNS 标签。
//
// 只保留 ASCII 字母、数字与连字符；无法转换时返回空字符串，由调用方改用随机串。
func Slugify(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case r == '-' || r == '_' || r == ' ' || r == '.':
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > MaxLabelLen {
		out = strings.Trim(out[:MaxLabelLen], "-")
	}
	if out == "" || strings.HasPrefix(out, "-") {
		return ""
	}
	return out
}

// RandomSubdomain 生成指定长度的随机子域名前缀。
func RandomSubdomain(n int) string {
	if n < 4 {
		n = 4
	}
	if n > 32 {
		n = 32
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		// 极端情况下退化为固定字符串，避免生成空标签。
		return strings.Repeat("x", n)
	}
	out := make([]byte, n)
	for i, v := range buf {
		out[i] = randomAlphabet[int(v)%len(randomAlphabet)]
	}
	return string(out)
}

// Allocate 按分配方式决定子域名前缀。
//
// mode: auto（按应用名称）/ random / manual。返回空前缀表示需要调用方重试随机。
func Allocate(mode, name, manual string, randomLen int) (string, error) {
	switch mode {
	case "manual":
		sub, err := ValidateSubdomain(manual)
		if err != nil {
			return "", err
		}
		return sub, nil
	case "random":
		return RandomSubdomain(randomLen), nil
	case "auto", "":
		if sub := Slugify(name); sub != "" {
			return sub, nil
		}
		return RandomSubdomain(randomLen), nil
	default:
		return "", fmt.Errorf("未知的子域名分配方式: %s", mode)
	}
}

// FullDomain 拼接完整域名。
func FullDomain(sub, base string) string {
	s := strings.ToLower(strings.TrimSpace(sub))
	if s == ApexLabel || s == "" {
		return NormalizeDomain(base)
	}
	return s + "." + NormalizeDomain(base)
}

// Covers 判断证书域名（可能含通配符）是否覆盖目标域名。
func Covers(certName, host string) bool {
	certName = strings.ToLower(strings.TrimSpace(certName))
	host = strings.ToLower(strings.TrimSpace(host))
	if certName == host {
		return true
	}
	if !strings.HasPrefix(certName, "*.") {
		return false
	}
	suffix := certName[1:] // ".a.domain.com"
	if !strings.HasSuffix(host, suffix) {
		return false
	}
	rest := strings.TrimSuffix(host, suffix)
	// 通配符只覆盖一级。
	return rest != "" && !strings.Contains(rest, ".")
}

// WildcardFor 返回基础域名对应的泛域名。
func WildcardFor(base string) string {
	return "*." + NormalizeDomain(base)
}

// DefaultTLSStrategy 解析基础域名的默认 HTTPS 策略。
func DefaultTLSStrategy(d *storage.BaseDomain, fallback string) string {
	if d != nil && d.DefaultTLSStrategy != "" && d.DefaultTLSStrategy != storage.TLSInherit {
		return d.DefaultTLSStrategy
	}
	if fallback == "" || fallback == storage.TLSInherit {
		return storage.TLSAuto
	}
	return fallback
}
