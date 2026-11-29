package domain

import (
	"strings"
	"testing"
)

func TestSlugify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"blog", "blog"},
		{"My Blog", "my-blog"},
		{"My_Blog.v2", "my-blog-v2"},
		{"--hello--", "hello"},
		{"博客系统", ""},
		{"", ""},
		{"UPPER", "upper"},
		{"a b  c", "a-b-c"},
	}
	for _, c := range cases {
		if got := Slugify(c.in); got != c.want {
			t.Errorf("Slugify(%q)=%q, want %q", c.in, got, c.want)
		}
	}
	if got := Slugify(strings.Repeat("a", 100)); len(got) > MaxLabelLen {
		t.Errorf("Slugify 超长结果未截断: %d", len(got))
	}
}

func TestValidateBaseDomain(t *testing.T) {
	ok := []string{"a.domain.com", "A.Domain.COM.", " example.com ", "my-app.example.net"}
	for _, in := range ok {
		if _, err := ValidateBaseDomain(in); err != nil {
			t.Errorf("ValidateBaseDomain(%q) 应为合法: %v", in, err)
		}
	}
	// 允许 * 只出现在最左侧，且会被规范化为基础域名本身
	if got, err := ValidateBaseDomain("*.a.domain.com"); err != nil || got != "a.domain.com" {
		t.Errorf("通配符输入应规范化为 a.domain.com, got %q err %v", got, err)
	}
	bad := []string{"", "localhost", "a.*.com", "a.com/x", "http://a.com", "-a.com", "a-.com", "a..com", "a.c", "a.com:8080"}
	for _, in := range bad {
		if _, err := ValidateBaseDomain(in); err == nil {
			t.Errorf("ValidateBaseDomain(%q) 应为非法", in)
		}
	}
}

func TestValidateSubdomain(t *testing.T) {
	if _, err := ValidateSubdomain("Blog"); err != nil {
		t.Errorf("大写应被规范化为小写: %v", err)
	}
	bad := []string{"", "-blog", "blog-", "b_log", strings.Repeat("a", 64), "博客", "a.b"}
	for _, in := range bad {
		if _, err := ValidateSubdomain(in); err == nil {
			t.Errorf("ValidateSubdomain(%q) 应为非法", in)
		}
	}
}

func TestRandomSubdomain(t *testing.T) {
	for _, n := range []int{4, 8, 16, 32} {
		s := RandomSubdomain(n)
		if len(s) != n {
			t.Fatalf("长度应为 %d，实际 %d", n, len(s))
		}
		if strings.ContainsAny(s, "lo01") {
			t.Errorf("随机串不应包含易混淆字符: %s", s)
		}
	}
	if RandomSubdomain(8) == RandomSubdomain(8) {
		t.Log("随机串偶发相同（可接受的低概率事件）")
	}
}

func TestAllocate(t *testing.T) {
	if sub, err := Allocate("auto", "blog", "", 8); err != nil || sub != "blog" {
		t.Fatalf("auto 模式应按名称生成, got %q err %v", sub, err)
	}
	sub, err := Allocate("auto", "中文名称", "", 8)
	if err != nil || len(sub) != 8 {
		t.Fatalf("无法转换时应回退随机串, got %q err %v", sub, err)
	}
	if _, err := Allocate("manual", "blog", "my-app", 8); err != nil {
		t.Fatalf("manual 模式应使用指定值: %v", err)
	}
	if _, err := Allocate("manual", "blog", "-bad-", 8); err == nil {
		t.Fatal("manual 模式应拒绝非法前缀")
	}
	if _, err := Allocate("unknown", "blog", "", 8); err == nil {
		t.Fatal("未知分配方式应报错")
	}
}

func TestCovers(t *testing.T) {
	cases := []struct {
		cert, host string
		want       bool
	}{
		{"*.a.domain.com", "blog.a.domain.com", true},
		{"*.a.domain.com", "a.domain.com", false},
		{"*.a.domain.com", "x.blog.a.domain.com", false},
		{"blog.a.domain.com", "blog.a.domain.com", true},
		{"*.a.domain.com", "b.a.domain.com", true},
	}
	for _, c := range cases {
		if got := Covers(c.cert, c.host); got != c.want {
			t.Errorf("Covers(%q,%q)=%v, want %v", c.cert, c.host, got, c.want)
		}
	}
}

func TestFullDomainAndWildcard(t *testing.T) {
	if got := FullDomain("Blog", "A.Domain.com"); got != "blog.a.domain.com" {
		t.Errorf("FullDomain=%q", got)
	}
	if got := WildcardFor("a.domain.com"); got != "*.a.domain.com" {
		t.Errorf("WildcardFor=%q", got)
	}
}

func TestApexSubdomain(t *testing.T) {
	if sub, err := ValidateSubdomain("@"); err != nil || sub != "@" {
		t.Fatalf("允许 @ 表示根域, got %q err %v", sub, err)
	}
	if got := FullDomain("@", "r.nxsir.cn"); got != "r.nxsir.cn" {
		t.Errorf("根域 FullDomain 应为 r.nxsir.cn，实际 %q", got)
	}
	if got := FullDomain("blog", "r.nxsir.cn"); got != "blog.r.nxsir.cn" {
		t.Errorf("普通子域 FullDomain 错误: %q", got)
	}
	// 泛域名证书不覆盖根域：必须单独签发
	if Covers("*.r.nxsir.cn", "r.nxsir.cn") {
		t.Error("通配符不应覆盖根域")
	}
}
