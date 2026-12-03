package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"
)

// mailSettings is the SMTP subset consumed by the sender. The password is decrypted
// by the caller immediately before Send and must never be logged.
type mailSettings struct {
	Host       string
	Port       int
	Security   string // starttls or tls
	Username   string
	Password   string
	From       string
	Recipients []string
}

type alertMailSender interface {
	Send(context.Context, mailSettings, string, string) error
}

// alertTLSRoots 仅测试注入自签 CA;生产为 nil,走系统根证书校验。
var alertTLSRoots *x509.CertPool

func alertTLSConfig(host string) *tls.Config {
	return &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12, RootCAs: alertTLSRoots}
}

type smtpAlertSender struct{}

func (smtpAlertSender) Send(ctx context.Context, c mailSettings, subject, body string) error {
	if err := validateMailSettings(c); err != nil {
		return err
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	dialer := net.Dialer{Timeout: 8 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("SMTP 连接失败: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	var client *smtp.Client
	if c.Security == "tls" {
		tlsConn := tls.Client(conn, alertTLSConfig(c.Host))
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("SMTP TLS 握手失败: %w", err)
		}
		client, err = smtp.NewClient(tlsConn, c.Host)
	} else {
		client, err = smtp.NewClient(conn, c.Host)
	}
	if err != nil {
		return fmt.Errorf("SMTP 初始化失败: %w", err)
	}
	defer client.Close()

	if c.Security == "starttls" {
		ok, _ := client.Extension("STARTTLS")
		if !ok {
			return fmt.Errorf("SMTP 服务器不支持 STARTTLS")
		}
		if err := client.StartTLS(alertTLSConfig(c.Host)); err != nil {
			return fmt.Errorf("SMTP STARTTLS 失败: %w", err)
		}
	}
	if c.Username != "" {
		if ok, _ := client.Extension("AUTH"); !ok {
			return fmt.Errorf("SMTP 服务器不支持 AUTH")
		}
		if err := client.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("SMTP 认证失败: %w", err)
		}
	}
	from, _ := mail.ParseAddress(c.From)
	to := make([]string, 0, len(c.Recipients))
	for _, raw := range c.Recipients {
		a, _ := mail.ParseAddress(strings.TrimSpace(raw))
		to = append(to, a.Address)
	}
	if err := client.Mail(from.Address); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}
	for _, recipient := range to {
		if err := client.Rcpt(recipient); err != nil {
			return fmt.Errorf("SMTP RCPT TO 失败: %w", err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败: %w", err)
	}
	encodedSubject := mime.QEncoding.Encode("UTF-8", cleanHeader(subject))
	msg := "From: " + from.String() + "\r\nTo: " + strings.Join(to, ", ") + "\r\nSubject: " + encodedSubject + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + strings.ReplaceAll(body, "\n", "\r\n")
	if _, err := w.Write([]byte(msg)); err != nil {
		_ = w.Close()
		return fmt.Errorf("SMTP 写入邮件失败: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("SMTP 提交邮件失败: %w", err)
	}
	return client.Quit()
}

func cleanHeader(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func validateMailSettings(c mailSettings) error {
	if strings.TrimSpace(c.Host) == "" {
		return fmt.Errorf("SMTP 主机不能为空")
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("SMTP 端口无效")
	}
	if c.Security != "starttls" && c.Security != "tls" {
		return fmt.Errorf("SMTP 安全模式必须为 starttls 或 tls")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return fmt.Errorf("发件人邮箱无效")
	}
	if len(c.Recipients) == 0 {
		return fmt.Errorf("至少需要一个收件人")
	}
	for _, raw := range c.Recipients {
		if _, err := mail.ParseAddress(strings.TrimSpace(raw)); err != nil {
			return fmt.Errorf("收件人邮箱无效")
		}
	}
	return nil
}
