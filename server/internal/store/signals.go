package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/google/uuid"
)

func newID() string { return uuid.NewString() }

// Signal 是一次客户端原始信号上报。
type Signal struct {
	DeviceID   string
	Platform   string
	ObservedAt time.Time // 客户端观测时间；零值表示未提供，写入时用 ReceivedAt
	ReceivedAt time.Time // 服务端接收时间；零值表示 now
	Payload    []byte    // signals 对象的原始 JSON
}

// Device 是一台上报过信号的设备及其最近一次观测。
type Device struct {
	DeviceID       string
	Platform       string
	FirstSeenAt    time.Time
	LastSeenAt     time.Time
	LastObservedAt time.Time
	LastPayload    []byte
}

// RecordSignals 批量写入原始信号，并更新 devices 中每台设备的最近观测。
func (s *Store) RecordSignals(ctx context.Context, signals []Signal) error {
	if len(signals) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin record signals: %w", err)
	}
	defer tx.Rollback()

	for i := range signals {
		sig := signals[i]
		if sig.DeviceID == "" {
			return fmt.Errorf("store: signal %d: device id is required", i)
		}
		platform := sig.Platform
		if platform == "" {
			platform = "unknown"
		}
		recv := sig.ReceivedAt.UTC()
		if sig.ReceivedAt.IsZero() {
			recv = s.Now()
		}
		obs := sig.ObservedAt.UTC()
		if sig.ObservedAt.IsZero() {
			obs = recv
		}
		payload := string(sig.Payload)
		if payload == "" {
			payload = "{}"
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO raw_signals (device_id, platform, observed_at, received_at, payload)
			 VALUES (?, ?, ?, ?, ?)`,
			sig.DeviceID, platform, FormatTime(obs), FormatTime(recv), payload,
		); err != nil {
			return fmt.Errorf("store: insert raw signal: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO devices (device_id, platform, first_seen_at, last_seen_at, last_observed_at, last_payload)
			 VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(device_id) DO UPDATE SET
			   platform = excluded.platform,
			   last_seen_at = excluded.last_seen_at,
			   last_observed_at = CASE
			     WHEN excluded.last_observed_at >= devices.last_observed_at THEN excluded.last_observed_at
			     ELSE devices.last_observed_at END,
			   last_payload = CASE
			     WHEN excluded.last_observed_at >= devices.last_observed_at THEN excluded.last_payload
			     ELSE devices.last_payload END`,
			sig.DeviceID, platform, FormatTime(recv), FormatTime(recv), FormatTime(obs), payload,
		); err != nil {
			return fmt.Errorf("store: upsert device: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit signals: %w", err)
	}
	return nil
}

const signalColumns = `device_id, platform, observed_at, received_at, payload`

func scanSignal(sc interface{ Scan(...any) error }) (Signal, error) {
	var (
		sig      Signal
		obs, rec string
		payload  jsonText
	)
	if err := sc.Scan(&sig.DeviceID, &sig.Platform, &obs, &rec, &payload); err != nil {
		return Signal{}, err
	}
	sig.Payload = []byte(payload)
	var err error
	if sig.ObservedAt, err = scanTime(obs); err != nil {
		return Signal{}, err
	}
	if sig.ReceivedAt, err = scanTime(rec); err != nil {
		return Signal{}, err
	}
	return sig, nil
}

// LatestSignals 返回每台设备最新的一条信号，按观测时间倒序。
func (s *Store) LatestSignals(ctx context.Context) ([]Signal, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT r.device_id, r.platform, r.observed_at, r.received_at, r.payload
		FROM raw_signals r
		WHERE r.id = (
		    SELECT x.id FROM raw_signals x
		    WHERE x.device_id = r.device_id
		    ORDER BY x.observed_at DESC, x.id DESC LIMIT 1)
		ORDER BY r.observed_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: query latest signals: %w", err)
	}
	defer rows.Close()
	out := make([]Signal, 0, 4)
	for rows.Next() {
		sig, err := scanSignal(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan latest signal: %w", err)
		}
		out = append(out, sig)
	}
	return out, rows.Err()
}

// LatestSignalForDevice 返回指定设备最新的一条信号。
func (s *Store) LatestSignalForDevice(ctx context.Context, deviceID string) (*Signal, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT `+signalColumns+` FROM raw_signals
		WHERE device_id = ? ORDER BY observed_at DESC, id DESC LIMIT 1`, deviceID)
	sig, err := scanSignal(row)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("%w: device %q", ErrNotFound, deviceID)
		}
		return nil, fmt.Errorf("store: query device signal: %w", err)
	}
	return &sig, nil
}

// RecentSignals 返回某设备自 since 起的信号，最新的在前。
func (s *Store) RecentSignals(ctx context.Context, deviceID string, since time.Time, limit int) ([]Signal, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+signalColumns+` FROM raw_signals
		WHERE device_id = ? AND observed_at >= ?
		ORDER BY observed_at DESC, id DESC LIMIT ?`,
		deviceID, FormatTime(since), limit)
	if err != nil {
		return nil, fmt.Errorf("store: query recent signals: %w", err)
	}
	defer rows.Close()
	out := make([]Signal, 0, limit)
	for rows.Next() {
		sig, err := scanSignal(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan recent signal: %w", err)
		}
		out = append(out, sig)
	}
	return out, rows.Err()
}

// PruneSignals 删除 observed_at 早于 before 的信号，返回删除行数。
func (s *Store) PruneSignals(ctx context.Context, before time.Time) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM raw_signals WHERE observed_at < ?`, FormatTime(before))
	if err != nil {
		return 0, fmt.Errorf("store: prune signals: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ListDevices 返回所有上报过信号的设备，最近活跃的在前。
func (s *Store) ListDevices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT device_id, platform, first_seen_at, last_seen_at, last_observed_at, last_payload
		FROM devices ORDER BY last_observed_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: query devices: %w", err)
	}
	defer rows.Close()
	out := make([]Device, 0, 4)
	for rows.Next() {
		var (
			d                    Device
			first, last, lastObs string
			payload              jsonText
		)
		if err := rows.Scan(&d.DeviceID, &d.Platform, &first, &last, &lastObs, &payload); err != nil {
			return nil, fmt.Errorf("store: scan device: %w", err)
		}
		if d.FirstSeenAt, err = scanTime(first); err != nil {
			return nil, err
		}
		if d.LastSeenAt, err = scanTime(last); err != nil {
			return nil, err
		}
		if d.LastObservedAt, err = scanTime(lastObs); err != nil {
			return nil, err
		}
		d.LastPayload = []byte(payload)
		out = append(out, d)
	}
	return out, rows.Err()
}

// jsonText 让 []byte 以 TEXT 形式写入/读出，避免驱动把 []byte 当 BLOB。
type jsonText string

func (j *jsonText) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*j = ""
	case string:
		*j = jsonText(v)
	case []byte:
		*j = jsonText(v)
	default:
		return fmt.Errorf("store: cannot scan %T into json text", src)
	}
	return nil
}
