package server

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"
)

// startFakeSMTP 起一个本地 TLS SMTP 服务,返回地址、收信通道与清理函数。
func startFakeSMTP(t *testing.T) (addr string, messages <-chan string) {
	t.Helper()
	cert := selfSignedCert(t)
	roots := x509.NewCertPool()
	roots.AddCert(cert.Leaf)
	alertTLSRoots = roots
	t.Cleanup(func() { alertTLSRoots = nil })

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ch := make(chan string, 4)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				write := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
				write("220 fake ESMTP")
				var body strings.Builder
				inData := false
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					line = strings.TrimRight(line, "\r\n")
					if inData {
						if line == "." {
							inData = false
							ch <- body.String()
							write("250 OK queued")
							continue
						}
						body.WriteString(line + "\n")
						continue
					}
					up := strings.ToUpper(line)
					switch {
					case strings.HasPrefix(up, "EHLO"), strings.HasPrefix(up, "HELO"):
						write("250-fake")
						write("250 AUTH PLAIN LOGIN")
					case strings.HasPrefix(up, "AUTH"):
						write("235 2.7.0 auth ok")
					case strings.HasPrefix(up, "MAIL FROM"), strings.HasPrefix(up, "RCPT TO"):
						write("250 2.1.0 ok")
					case strings.HasPrefix(up, "DATA"):
						inData = true
						write("354 end with .")
					case strings.HasPrefix(up, "QUIT"):
						write("221 bye")
						return
					default:
						write("250 ok")
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String(), ch
}

func selfSignedCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		IsCA:                  true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// TestSMTPMailerOverTLS 校验真实 SMTP 传输路径:隐式 TLS + AUTH + 中文主题编码。
func TestSMTPMailerOverTLS(t *testing.T) {
	addr, messages := startFakeSMTP(t)
	host, portStr, _ := net.SplitHostPort(addr)
	var port int
	for _, ch := range portStr {
		port = port*10 + int(ch-'0')
	}
	cfg := mailSettings{Host: host, Port: port, Security: "tls", Username: "user", Password: "secret",
		From: "alerts@example.com", Recipients: []string{"ops@example.com"}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := (smtpAlertSender{}).Send(ctx, cfg, "[牧云告警] 节点A - CPU 超过阈值", "当前值 95%"); err != nil {
		t.Fatalf("TLS SMTP 发送失败: %v", err)
	}
	select {
	case got := <-messages:
		if !strings.Contains(got, "Subject:") || !strings.Contains(got, "ops@example.com") {
			t.Fatalf("邮件缺少必要头: %s", got)
		}
		// 中文主题必须以 RFC2047 编码,不能裸写
		if strings.Contains(got, "牧云告警") {
			t.Fatalf("subject should be MIME encoded: %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("假 SMTP 未收到邮件")
	}
}
