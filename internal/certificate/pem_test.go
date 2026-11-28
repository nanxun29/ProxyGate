package certificate

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"
)

func makeCert(t *testing.T, sans []string, notAfter time.Time) (certPEM, keyPEM []byte, key *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: sans[0]},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              sans,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb})
	return
}

func TestParsePEMSuccess(t *testing.T) {
	certPEM, keyPEM, _ := makeCert(t, []string{"*.a.test.local", "a.test.local"}, time.Now().Add(90*24*time.Hour))
	p, err := ParsePEM(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !p.IsWildcard {
		t.Error("应识别为泛域名证书")
	}
	if len(p.SANs) != 2 {
		t.Errorf("SAN 数量应为 2，实际 %d", len(p.SANs))
	}
	if !p.Covers("blog.a.test.local") {
		t.Error("应覆盖 blog.a.test.local")
	}
	if p.Covers("a.other.local") {
		t.Error("不应覆盖其他域名")
	}
	if !p.IsSelfSigned {
		t.Error("应识别为自签名证书")
	}
	if p.Serial == "" || p.Fingerprint == "" {
		t.Error("序列号与指纹不应为空")
	}
}

func TestParsePEMMismatch(t *testing.T) {
	certPEM, _, _ := makeCert(t, []string{"a.test.local"}, time.Now().Add(24*time.Hour))
	_, otherKey, _ := makeCert(t, []string{"b.test.local"}, time.Now().Add(24*time.Hour))
	if _, err := ParsePEM(certPEM, otherKey); err == nil {
		t.Fatal("证书与私钥不匹配应报错")
	}
}

func TestParsePEMGarbage(t *testing.T) {
	_, keyPEM, _ := makeCert(t, []string{"a.test.local"}, time.Now().Add(24*time.Hour))
	cases := [][2][]byte{
		{nil, keyPEM},
		{[]byte("not a cert"), keyPEM},
		{[]byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), keyPEM},
	}
	for _, c := range cases {
		if _, err := ParsePEM(c[0], c[1]); err == nil {
			t.Error("非法证书内容应报错")
		}
	}
}

func TestParsePEMExpired(t *testing.T) {
	certPEM, keyPEM, _ := makeCert(t, []string{"a.test.local"}, time.Now().Add(-time.Hour))
	p, err := ParsePEM(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("过期证书仍应可解析: %v", err)
	}
	found := false
	for _, w := range p.Warnings {
		if w == "该证书已过期" {
			found = true
		}
	}
	if !found {
		t.Error("应给出过期提示")
	}
}

func TestParseCertOnly(t *testing.T) {
	certPEM, _, _ := makeCert(t, []string{"x.test.local"}, time.Now().Add(time.Hour))
	p, err := ParseCertOnly(certPEM)
	if err != nil {
		t.Fatalf("仅证书解析失败: %v", err)
	}
	if p.SANs[0] != "x.test.local" {
		t.Errorf("SAN 解析错误: %v", p.SANs)
	}
}
