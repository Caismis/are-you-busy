package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/attention-gateway/client-windows/internal/protocol"
)

// Stats 是最近一次 HTTP 通信的结果，供设置窗口显示连接状态。
type Stats struct {
	LastSuccess time.Time
	LastErrorAt time.Time
	LastError   string
	// Devices 是网关上报过的设备数（来自 /api/v1/status，探测失败时保留上一次）。
	Devices int

	connected bool
}

// Connected 表示最近一次通信是否成功。
//
// 不能用 LastSuccess/LastErrorAt 的先后判断：Windows 的系统时钟粒度较粗，
// 同一次测试里两次通信可能拿到相同时间戳。record 在事件发生时直接记录结果。
func (s Stats) Connected() bool { return s.connected }

// Dynamic 是可在运行期热替换 server/token/device 的 HTTP 客户端。
//
// 设置窗口保存后不需要重启进程：main 订阅 config.Store 的变更，
// 调用 Apply 构造新 Client 并原子替换。旧 Client 上正在进行的请求
// 会安全跑完（http.Client 本身可并发使用），新请求走新配置。
type Dynamic struct {
	mu            sync.RWMutex
	client        *Client
	userAgent     string
	stats         Stats
	onStatsChange func()
}

// NewDynamic 构造 Dynamic，并记录 User-Agent 以便重建时保持一致。
func NewDynamic(baseURL, token, deviceID string, timeout time.Duration, opts ...Option) (*Dynamic, error) {
	c, err := New(baseURL, token, deviceID, timeout, opts...)
	if err != nil {
		return nil, err
	}
	return &Dynamic{client: c, userAgent: c.userAgent}, nil
}

// Apply 用新的连接参数替换内部 Client。参数非法时返回错误，旧配置保持不变。
func (d *Dynamic) Apply(baseURL, token, deviceID string, timeout time.Duration) error {
	c, err := New(baseURL, token, deviceID, timeout, WithUserAgent(d.userAgent))
	if err != nil {
		return err
	}
	d.mu.Lock()
	d.client = c
	d.mu.Unlock()
	d.emitStatsChange()
	return nil
}

// SetOnStatsChange 注册通信结果/设备数变化回调（例如托盘状态刷新）。
// 回调不在锁内执行；动态客户端的 worker goroutine 可以安全调用它。
func (d *Dynamic) SetOnStatsChange(fn func()) {
	d.mu.Lock()
	d.onStatsChange = fn
	d.mu.Unlock()
}

// Stats 返回最近一次通信结果。
func (d *Dynamic) Stats() Stats {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.stats
}

// DeviceID 返回当前 client 的设备标识。
func (d *Dynamic) DeviceID() string {
	return d.current().DeviceID()
}

// DeviceCount 请求 /api/v1/status，返回网关上报过的设备数。
//
// 设置窗口状态条用它显示「N 台设备」；失败时保持上一次的值不动，
// 状态条仍然以最近一次通信结果为准（不因这一次探测失败就翻成未连接）。
func (d *Dynamic) DeviceCount(ctx context.Context) (int, error) {
	c := d.current()
	data, err := c.do(ctx, http.MethodGet, "/api/v1/status", nil, nil,
		http.StatusOK)
	if err != nil {
		return 0, err
	}
	var body struct {
		DeviceCount int `json:"deviceCount"`
	}
	if err := json.Unmarshal(data, &body); err != nil {
		return 0, fmt.Errorf("api: decode status: %w", err)
	}
	return body.DeviceCount, nil
}

// SetDeviceCount 记录网关上报过的设备数（设置窗口的状态条用）。
func (d *Dynamic) SetDeviceCount(n int) {
	d.mu.Lock()
	d.stats.Devices = n
	d.mu.Unlock()
	d.emitStatsChange()
}

// PostSignal 上报一条原始信号。
func (d *Dynamic) PostSignal(ctx context.Context, sig protocol.Signal) error {
	err := d.current().PostSignal(ctx, sig)
	d.record(err)
	return err
}

// PostSignals 上报一批原始信号。
func (d *Dynamic) PostSignals(ctx context.Context, sigs []protocol.Signal) error {
	err := d.current().PostSignals(ctx, sigs)
	d.record(err)
	return err
}

// PendingNotifications 拉取待投递通知。
func (d *Dynamic) PendingNotifications(ctx context.Context, deviceID string) (protocol.PendingResult, error) {
	res, err := d.current().PendingNotifications(ctx, deviceID)
	d.record(err)
	return res, err
}

// AckNotification 上报投递结果。
func (d *Dynamic) AckNotification(ctx context.Context, id string, req protocol.AckRequest) error {
	err := d.current().AckNotification(ctx, id, req)
	d.record(err)
	return err
}

func (d *Dynamic) current() *Client {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.client
}

func (d *Dynamic) record(err error) {
	now := time.Now()
	d.mu.Lock()
	if err == nil {
		d.stats.LastSuccess = now
		d.stats.LastError = ""
		d.stats.connected = true
	} else {
		d.stats.LastErrorAt = now
		d.stats.LastError = err.Error()
		d.stats.connected = false
	}
	d.mu.Unlock()
	d.emitStatsChange()
}

func (d *Dynamic) emitStatsChange() {
	d.mu.RLock()
	fn := d.onStatsChange
	d.mu.RUnlock()
	if fn != nil {
		fn()
	}
}
