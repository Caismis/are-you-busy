package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net"
	"strings"
)

// ErrorKind 是跨端统一的网关错误语义。三端各自做 i18n，但 kind 的用户含义与下一步必须一致。
// 对照表见 docs/ERROR_COPY.md。
type ErrorKind string

const (
	ErrBadInput          ErrorKind = "bad_url"
	ErrDNS               ErrorKind = "dns"
	ErrConnectionRefused ErrorKind = "connection_refused"
	ErrTimeout           ErrorKind = "timeout"
	ErrUnauthorized      ErrorKind = "unauthorized"
	ErrTLS               ErrorKind = "tls"
	ErrServer            ErrorKind = "server"
	ErrStorage           ErrorKind = "storage"
	ErrNetwork           ErrorKind = "network"
	ErrContract          ErrorKind = "contract"
)

// ClassifyError 把底层网络/TLS 错误归入用户可理解的语义；技术细节仍保留在日志里。
func ClassifyError(err error) ErrorKind {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrTimeout
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.Timeout() {
			return ErrTimeout
		}
		return ErrDNS
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrTimeout
	}
	var certErr *tls.CertificateVerificationError
	if errors.As(err, &certErr) {
		return ErrTLS
	}
	var recordErr tls.RecordHeaderError
	if errors.As(err, &recordErr) {
		return ErrTLS
	}
	if isConnectionRefusedError(err) {
		return ErrConnectionRefused
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "connection refused") || strings.Contains(msg, "econnrefused"):
		return ErrConnectionRefused
	case strings.Contains(msg, "tls:") || strings.Contains(msg, "x509:") || strings.Contains(msg, "certificate"):
		return ErrTLS
	case strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "timed out"):
		return ErrTimeout
	case strings.Contains(msg, "no such host") || strings.Contains(msg, "name resolution") || strings.Contains(msg, "dns"):
		return ErrDNS
	}
	return ErrNetwork
}

// ServerErrorCode 提取 server 错误信封 {"error":{"code":"..."}} 中的机器码。
func ServerErrorCode(body string) string {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(body), &envelope) != nil {
		return ""
	}
	return envelope.Error.Code
}

// ClassifyHTTP 把 HTTP 状态和 server 错误信封归入统一语义。
func ClassifyHTTP(status int, serverCode string) ErrorKind {
	switch {
	case status == 401 || status == 403:
		return ErrUnauthorized
	case serverCode == "storage_unavailable":
		return ErrStorage
	case status == 408 || status == 504:
		return ErrTimeout
	case status >= 500:
		return ErrServer
	default:
		return ErrContract
	}
}
