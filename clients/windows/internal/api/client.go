// Package api 是 Windows 客户端的 HTTP 客户端。
//
// 协议见 docs/ARCHITECTURE.md：
//
//	POST /api/v1/signals                      上报原始信号
//	GET  /api/v1/notifications/pending?deviceId=  拉取待投递通知
//	POST /api/v1/notifications/{id}/ack       上报投递结果
//
// 认证：单用户自托管，默认 bearer token（AGW_TOKEN）。
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"net/url"
	"strings"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// maxBody 限制响应体大小，避免异常响应把内存吃满。
const maxBody = 1 << 20

// HTTPError 表示 server 返回了非 2xx 状态。
type HTTPError struct {
	Method     string
	Path       string
	StatusCode int
	Body       string
}

func (e *HTTPError) Error() string {
	body := e.Body
	if len(body) > 200 {
		body = body[:200] + "..."
	}
	return fmt.Sprintf("api: %s %s: status %d: %s", e.Method, e.Path, e.StatusCode, body)
}

// Retryable 表示这次失败过一会儿值得重试。
//
// 408/425/429 和 5xx 是暂时性问题，应该重试。
// 401/403 是 token 配置问题：数据不能丢，保留在本地缓存里等配置修好再补报，
// 所以这里也按「可重试」处理（否则用户漏配 AGW_TOKEN 时历史信号会被直接丢掉）。
// 其余 4xx 是协议问题（例如 400 字段非法），重试无意义。
func (e *HTTPError) Retryable() bool {
	switch e.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return true
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return e.StatusCode >= 500
}

// Permanent 实现 reporter 使用的接口：server 明确拒绝，重试无意义。
func (e *HTTPError) Permanent() bool { return !e.Retryable() }

// IsRetryable 判断错误是否值得重试（包括网络错误、超时）。
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return he.Retryable()
	}
	// 主动取消不算重试（进程退出）。
	if errors.Is(err, context.Canceled) {
		return false
	}
	return true
}

// IsPermanent 判断错误是否应该丢弃这条数据（server 明确拒绝）。
func IsPermanent(err error) bool {
	if err == nil {
		return false
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return !he.Retryable()
	}
	return false
}

// IsUnauthorized 判断是否是 token 问题。
func IsUnauthorized(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.StatusCode == http.StatusUnauthorized
}

// Client 是 server HTTP 客户端。
type Client struct {
	baseURL   *url.URL
	token     string
	deviceID  string
	http      *http.Client
	userAgent string
}

// Option 自定义 Client。
type Option func(*Client)

// WithHTTPClient 注入自定义 http.Client（测试用）。
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.http = hc
		}
	}
}

// WithUserAgent 设置 User-Agent。
func WithUserAgent(ua string) Option {
	return func(c *Client) {
		if ua != "" {
			c.userAgent = ua
		}
	}
}

// New 构造客户端。timeout 是单次请求超时。
func New(baseURL, token, deviceID string, timeout time.Duration, opts ...Option) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("api: base url is required")
	}
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("api: parse base url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("api: base url must be http(s), got %q", baseURL)
	}
	if deviceID == "" {
		return nil, errors.New("api: device id is required")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	c := &Client{
		baseURL:   u,
		token:     token,
		deviceID:  deviceID,
		http:      &http.Client{Timeout: timeout},
		userAgent: "attention-gateway-windows/dev",
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// PostSignal 上报一条原始信号。
func (c *Client) PostSignal(ctx context.Context, sig protocol.Signal) error {
	return c.PostSignals(ctx, []protocol.Signal{sig})
}

// PostSignals 上报一批原始信号。
//
// server 的 handleSignals 同时接受单个对象和对象数组（上限 500 条），
// 统一返回 202。断网补报时用数组能显著减少请求数。
func (c *Client) PostSignals(ctx context.Context, sigs []protocol.Signal) error {
	if len(sigs) == 0 {
		return nil
	}
	for i := range sigs {
		if sigs[i].DeviceID == "" {
			sigs[i].DeviceID = c.deviceID
		}
	}
	payload := any(sigs)
	if len(sigs) == 1 {
		payload = sigs[0]
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("api: marshal signals: %w", err)
	}
	_, err = c.do(ctx, http.MethodPost, "/api/v1/signals", nil, body,
		http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent)
	return err
}

// PendingNotifications 拉取待投递通知。
//
// 返回的 NextPollAfter 来自 server 的 breakpoint 调度器：没到通知窗口时
// 它会建议更大的间隔，客户端应尊重，避免空转打 server。
func (c *Client) PendingNotifications(ctx context.Context, deviceID string, displayDwell time.Duration) (protocol.PendingResult, error) {
	if deviceID == "" {
		deviceID = c.deviceID
	}
	q := url.Values{"deviceId": []string{deviceID}}
	// 上报逐条展示间隔，server 按它给本轮领取条数封顶（租约感知），
	// 避免排在后面的条目还没弹出就被回收重投。0/负值不上报，server 不封顶。
	if displayDwell > 0 {
		q.Set("displayDwellSeconds", strconv.Itoa(int(displayDwell/time.Second)))
	}
	data, err := c.do(ctx, http.MethodGet, "/api/v1/notifications/pending", q, nil,
		http.StatusOK, http.StatusNoContent)
	if err != nil {
		return protocol.PendingResult{}, err
	}
	if len(data) == 0 {
		return protocol.PendingResult{}, nil
	}
	return protocol.DecodePending(data)
}

// GatewayStatus 读取 /api/v1/status 中与设备参与度相关的网关视图。
// 它只用于状态展示，不表示这次探测本身是一次信号上报。
func (c *Client) GatewayStatus(ctx context.Context) (protocol.GatewayStatus, error) {
	data, err := c.do(ctx, http.MethodGet, "/api/v1/status", nil, nil, http.StatusOK)
	if err != nil {
		return protocol.GatewayStatus{}, err
	}
	return protocol.DecodeGatewayStatus(data)
}

// AckNotification 上报通知投递结果。
func (c *Client) AckNotification(ctx context.Context, id string, req protocol.AckRequest) error {
	if id == "" {
		return errors.New("api: notification id is required")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("api: marshal ack: %w", err)
	}
	path := "/api/v1/notifications/" + url.PathEscape(id) + "/ack"
	_, err = c.do(ctx, http.MethodPost, path, nil, body,
		http.StatusOK, http.StatusAccepted, http.StatusNoContent)
	return err
}

func (c *Client) do(
	ctx context.Context,
	method, path string,
	query url.Values,
	body []byte,
	wantStatus ...int,
) ([]byte, error) {
	u := *c.baseURL
	u.Path = strings.TrimRight(u.Path, "/") + path
	if query != nil {
		u.RawQuery = query.Encode()
	}

	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return nil, fmt.Errorf("api: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("api: %s %s: %w", method, path, err)
	}
	defer func() {
		// 读完再关，保证连接可以复用；出错也不影响主流程。
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
	}()

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if readErr != nil {
		return nil, fmt.Errorf("api: read %s %s response: %w", method, path, readErr)
	}

	for _, want := range wantStatus {
		if resp.StatusCode == want {
			return data, nil
		}
	}
	return nil, &HTTPError{
		Method:     method,
		Path:       path,
		StatusCode: resp.StatusCode,
		Body:       strings.TrimSpace(string(data)),
	}
}

// DeviceID 返回客户端配置的设备标识。
func (c *Client) DeviceID() string { return c.deviceID }
