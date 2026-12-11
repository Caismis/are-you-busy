package settings

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	gatewayapi "github.com/attention-gateway/client-windows/internal/api"
	"github.com/attention-gateway/client-windows/internal/config"
)

// ConnResult 是一次「测试连接」的结果。
//
// 分两步测：先 /healthz（不需要 token）确认 server 活着，
// 再带 token 请求 /api/v1/status 确认认证和 API 都正常。
// 每步都记录状态码和耗时；网络/URL 错误单独放，方便界面区分展示。
type ConnResult struct {
	InputErr         error
	HealthStatus     int
	HealthLatency    time.Duration
	HealthErr        error
	HealthServerCode string
	StatusStatus     int
	StatusLatency    time.Duration
	StatusErr        error
	StatusServerCode string
}

// OK 报告两步是否都成功。
func (r ConnResult) OK() bool {
	return r.InputErr == nil && r.HealthErr == nil && r.HealthStatus == http.StatusOK &&
		r.StatusErr == nil && r.StatusStatus == http.StatusOK
}

// Kind 是测试结果的分类，用来决定 toast 的强调色。
type ResultKind int

// 测试结果分类。
const (
	ResultOK          ResultKind = iota // 两步都通过
	ResultAuthFailed                    // 网关活着，但凭证不被接受
	ResultUnreachable                   // 连不上网关（地址/网络问题）
	ResultPartial                       // 网关活着，但状态接口不正常
	ResultBadInput                      // 地址本身不合法
)

// Kind 返回结果分类。
func (r ConnResult) Kind() ResultKind {
	switch {
	case r.InputErr != nil:
		return ResultBadInput
	case r.HealthErr != nil || r.HealthStatus != http.StatusOK:
		return ResultUnreachable
	case r.StatusErr != nil:
		return ResultPartial
	case r.StatusStatus == http.StatusUnauthorized || r.StatusStatus == http.StatusForbidden:
		return ResultAuthFailed
	case r.StatusStatus != http.StatusOK:
		return ResultPartial
	default:
		return ResultOK
	}
}

// Message 把结果渲染成当前语言的单段文本（toast 正文）。
//
// 只报告下一步能做什么：连不上就说检查地址，凭证错就说换凭证。
// 注意：healthz 失败后不再测 status，所以「地址错」不会被报成「凭证错」。
func (r ConnResult) Message(lang Lang) string {
	switch r.Kind() {
	case ResultBadInput:
		return T(lang, MsgTestBadInput)
	case ResultUnreachable:
		if r.HealthErr != nil {
			return userErrorText(lang, gatewayapi.ClassifyError(r.HealthErr))
		}
		if r.HealthStatus != 0 {
			return userHTTPErrorText(lang, r.HealthStatus, r.HealthServerCode, func() string {
				return T(lang, MsgTestHealth, r.HealthStatus)
			})
		}
		return T(lang, MsgTestHealthErr)
	case ResultAuthFailed:
		return T(lang, MsgTestAuth, r.StatusStatus)
	case ResultPartial:
		if r.StatusErr != nil {
			return userErrorText(lang, gatewayapi.ClassifyError(r.StatusErr))
		}
		return userHTTPErrorText(lang, r.StatusStatus, r.StatusServerCode, func() string {
			return T(lang, MsgTestOKStatus, r.StatusStatus)
		})
	default:
		return T(lang, MsgTestOK, r.HealthLatency.Milliseconds(), r.StatusLatency.Milliseconds())
	}
}

func userHTTPErrorText(lang Lang, status int, serverCode string, fallback func() string) string {
	switch gatewayapi.ClassifyHTTP(status, serverCode) {
	case gatewayapi.ErrStorage:
		return T(lang, MsgErrStorage)
	case gatewayapi.ErrServer:
		return T(lang, MsgErrServer, status)
	case gatewayapi.ErrTimeout:
		return T(lang, MsgErrTimeout)
	default:
		return fallback()
	}
}

func userErrorText(lang Lang, kind gatewayapi.ErrorKind) string {
	switch kind {
	case gatewayapi.ErrDNS:
		return T(lang, MsgErrDNS)
	case gatewayapi.ErrConnectionRefused:
		return T(lang, MsgErrConnectionRefused)
	case gatewayapi.ErrTimeout:
		return T(lang, MsgErrTimeout)
	case gatewayapi.ErrTLS:
		return T(lang, MsgErrTLS)
	case gatewayapi.ErrUnauthorized:
		return T(lang, MsgTestAuth, 401)
	case gatewayapi.ErrStorage:
		return T(lang, MsgErrStorage)
	case gatewayapi.ErrServer:
		return T(lang, MsgErrServer, 500)
	case gatewayapi.ErrContract:
		return T(lang, MsgErrContract)
	default:
		return T(lang, MsgTestHealthErr)
	}
}

// ToastType 把结果映射成 toast 的类型（"error" 显示为危险色，空串为普通）。
func (r ConnResult) ToastType() string {
	switch r.Kind() {
	case ResultOK, ResultPartial:
		return ""
	default:
		return "error"
	}
}

// ConnTester 抽象「测试连接」，单元测试里可以注入假实现。
type ConnTester interface {
	Test(ctx context.Context, serverURL, token string) ConnResult
}

// HTTPTester 是真实实现。
type HTTPTester struct {
	client *http.Client
}

// NewHTTPTester 构造 HTTPTester；timeout <= 0 时用 10 秒。
func NewHTTPTester(timeout time.Duration) *HTTPTester {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &HTTPTester{client: &http.Client{Timeout: timeout}}
}

// Test 依次请求 /healthz 和 /api/v1/status。
func (h *HTTPTester) Test(ctx context.Context, serverURL, token string) ConnResult {
	base, err := normalizeServerURL(serverURL)
	if err != nil {
		return ConnResult{InputErr: err}
	}
	// 和保存时的规范化保持一致：token 两侧空白不算 token 的一部分。
	token = strings.TrimSpace(token)
	client := h.client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	res := ConnResult{}
	var body string
	res.HealthStatus, res.HealthLatency, res.HealthErr, body = probe(ctx, client, base+"/healthz", "")
	res.HealthServerCode = gatewayapi.ServerErrorCode(body)
	if res.HealthErr != nil || res.HealthStatus != http.StatusOK {
		return res
	}
	res.StatusStatus, res.StatusLatency, res.StatusErr, body = probe(ctx, client, base+"/api/v1/status", token)
	res.StatusServerCode = gatewayapi.ServerErrorCode(body)
	return res
}

// normalizeServerURL 校验并去掉尾部斜杠。
func normalizeServerURL(raw string) (string, error) {
	s := strings.TrimRight(strings.TrimSpace(raw), "/")
	if s == "" {
		return "", errors.New("server URL is empty")
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", fmt.Errorf("invalid server URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("server URL must be http(s), got %q", u.Scheme)
	}
	if u.Host == "" {
		return "", errors.New("server URL has no host")
	}
	return s, nil
}

// probe 发一个 GET，返回状态码、耗时、网络错误和截断后的响应体。
// 响应体只读前 64 KiB；UI 只提取 server 错误信封的机器码，技术细节留在日志。
func probe(ctx context.Context, client *http.Client, target, token string) (int, time.Duration, error, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, 0, err, ""
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "attention-gateway-windows-settings/"+config.VersionString)
	if token != "" {
		// 只在设置了 token 时发送 Authorization；空 token 让 server 明确返回 401，
		// 界面会提示「认证失败」而不是笼统的网络错误。
		req.Header.Set("Authorization", "Bearer "+token)
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, time.Since(start), err, ""
	}
	defer func() { _ = resp.Body.Close() }()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if readErr != nil {
		return resp.StatusCode, time.Since(start), readErr, ""
	}
	return resp.StatusCode, time.Since(start), nil, string(data)
}
