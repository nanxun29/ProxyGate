package acmeclient

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"testing"
	"time"

	"github.com/mholt/acmez/v3/acme"
)

func testChallenge(domain, token string) acme.Challenge {
	return acme.Challenge{
		Type:             acme.ChallengeTypeDNS01,
		Identifier:       acme.Identifier{Type: "dns", Value: domain},
		Token:            token,
		KeyAuthorization: token + ".account-thumbprint",
	}
}

func TestManualSolverPresent(t *testing.T) {
	var gotName, gotValue string
	s := NewManualSolver(func(name, value string) {
		gotName, gotValue = name, value
	}, time.Minute)

	ch := testChallenge("*.a.example.com", "tok123")
	if err := s.Present(context.Background(), ch); err != nil {
		t.Fatalf("Present 失败: %v", err)
	}
	if gotName != "_acme-challenge.*.a.example.com" && gotName != ch.DNS01TXTRecordName() {
		t.Errorf("TXT 记录名错误: %s", gotName)
	}
	sum := sha256.Sum256([]byte(ch.KeyAuthorization))
	want := base64.RawURLEncoding.EncodeToString(sum[:])
	if gotValue != want {
		t.Errorf("TXT 记录值错误: got %s want %s", gotValue, want)
	}
	if !s.Presented() {
		t.Error("Presented 应为 true")
	}
}

func TestManualSolverWaitAndConfirm(t *testing.T) {
	s := NewManualSolver(nil, 2*time.Second)
	ch := testChallenge("blog.a.example.com", "tok")

	done := make(chan error, 1)
	go func() { done <- s.Wait(context.Background(), ch) }()

	time.Sleep(50 * time.Millisecond)
	if !s.Confirm() {
		t.Fatal("首次 Confirm 应返回 true")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("确认后 Wait 应返回 nil: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("确认后 Wait 未返回")
	}
	if s.Confirm() {
		t.Error("重复 Confirm 应返回 false")
	}
}

func TestManualSolverWaitTimeout(t *testing.T) {
	s := NewManualSolver(nil, 100*time.Millisecond)
	start := time.Now()
	err := s.Wait(context.Background(), testChallenge("x.example.com", "tok"))
	if err == nil {
		t.Fatal("超时应返回错误")
	}
	if time.Since(start) < 100*time.Millisecond {
		t.Error("超时时间未生效")
	}
}

func TestManualSolverWaitContextCancel(t *testing.T) {
	s := NewManualSolver(nil, time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	if err := s.Wait(ctx, testChallenge("x.example.com", "tok")); err == nil {
		t.Fatal("上下文取消应返回错误")
	}
}

func TestAcmeDirectory(t *testing.T) {
	// 该函数在 certificate 包中按设置推导，这里仅校验常量语义的稳定性。
	if acme.ChallengeTypeDNS01 != "dns-01" {
		t.Fatalf("dns-01 常量变化: %s", acme.ChallengeTypeDNS01)
	}
}
