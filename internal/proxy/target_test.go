package proxy

import (
	"context"
	"net"
	"testing"
	"time"
)

func policy(extra ...string) TargetPolicy {
	return TargetPolicy{
		AllowPrivate:      true,
		ExtraBlockedCIDRs: extra,
		SelfPorts:         []int{80, 443, 8080},
		RegisteredDomains: []string{"blog.a.test.local", "a.test.local"},
	}
}

func TestValidateTargetBlocksMetadata(t *testing.T) {
	for _, host := range []string{"169.254.169.254", "100.100.100.200"} {
		if _, _, err := ValidateTarget(context.Background(), policy(), "http", host, 80); err == nil {
			t.Errorf("%s 应被拦截", host)
		}
	}
}

func TestValidateTargetBlocksLoop(t *testing.T) {
	// 指向自身监听端口
	if _, _, err := ValidateTarget(context.Background(), policy(), "http", "127.0.0.1", 8080); err == nil {
		t.Fatal("指向自身端口应被拦截")
	}
	// 指向自身域名
	if _, _, err := ValidateTarget(context.Background(), policy(), "http", "blog.a.test.local", 8080); err == nil {
		t.Fatal("指向已注册域名应被拦截")
	}
	// 普通内网端口允许
	if ips, _, err := ValidateTarget(context.Background(), policy(), "http", "127.0.0.1", 9000); err != nil {
		t.Fatalf("127.0.0.1:9000 应允许: %v", err)
	} else if len(ips) == 0 {
		t.Fatal("应返回解析结果")
	}
}

func TestValidateTargetPrivatePolicy(t *testing.T) {
	p := policy()
	p.AllowPrivate = false
	if _, _, err := ValidateTarget(context.Background(), p, "http", "192.168.1.10", 8080); err == nil {
		t.Fatal("禁止内网时 192.168.1.10 应被拦截")
	}
	p.AllowPrivate = true
	if _, _, err := ValidateTarget(context.Background(), p, "http", "192.168.1.10", 8080); err != nil {
		t.Fatalf("允许内网时应通过: %v", err)
	}
}

func TestValidateTargetExtraCIDR(t *testing.T) {
	p := policy("127.0.0.0/8")
	if _, _, err := ValidateTarget(context.Background(), p, "http", "127.0.0.1", 9000); err == nil {
		t.Fatal("自定义禁止网段应生效")
	}
	if _, _, err := ValidateTarget(context.Background(), policy(), "http", "127.0.0.1", 9000); err != nil {
		t.Fatalf("未配置额外网段时不应被拦截: %v", err)
	}
}

func TestValidateTargetInputValidation(t *testing.T) {
	bad := []struct {
		scheme, host string
		port         int
	}{
		{"ftp", "127.0.0.1", 80},
		{"http", "", 80},
		{"http", "http://x.com", 80},
		{"http", "127.0.0.1", 0},
		{"http", "127.0.0.1", 70000},
	}
	for _, b := range bad {
		if _, _, err := ValidateTarget(context.Background(), policy(), b.scheme, b.host, b.port); err == nil {
			t.Errorf("输入 %+v 应被拒绝", b)
		}
	}
}

func TestCheckHealth(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip("无法监听本地端口")
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	if _, err := CheckHealth(context.Background(), "http", "127.0.0.1", port, "", 2*time.Second); err != nil {
		t.Fatalf("本地端口应连通: %v", err)
	}
}
