package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

var baseTime = time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := OpenMemory()
	if err != nil {
		t.Fatalf("open memory store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	st.SetClock(func() time.Time { return baseTime })
	return st
}

func TestMigrationsAreIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "agw.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var version int
	if err := st.DB().QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(migrations) {
		t.Fatalf("version = %d, want %d", version, len(migrations))
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := Open(path)
	if err != nil {
		t.Fatalf("reopen migrated db: %v", err)
	}
	defer again.Close()
	if err := again.DB().QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(migrations) {
		t.Fatalf("version after reopen = %d", version)
	}
}

func TestOpenRestrictsDatabaseFilePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("os.Chmod does not provide POSIX owner-only semantics on Windows")
	}
	path := filepath.Join(t.TempDir(), "agw.db")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("stat %s: %v", p, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Errorf("%s mode = %o, want 600", p, got)
		}
	}
}

func TestMigrationV3AddsDeliveryConfirmationToExistingDB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agw.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := db.Exec(migrations[i]); err != nil {
			db.Close()
			t.Fatalf("apply fixture migration %d: %v", i+1, err)
		}
	}
	_, err = db.Exec(`
		INSERT INTO notifications (
		  id, source_agent, title, body, priority, delivery_policy, category, state,
		  target_device, deliver_after, expires_at, scheduled_for, delivered_at,
		  read_at, dismissed_at, attempts, last_error, metadata, created_at, updated_at
		) VALUES
		  ('old-fifth', 'agent', 'fifth', '', 'normal', 'immediate', '', 'delivered', '', NULL, NULL, NULL, ?, NULL, NULL, 5, '', NULL, ?, ?),
		  ('old-second', 'agent', 'second', '', 'normal', 'immediate', '', 'delivered', '', NULL, NULL, NULL, ?, NULL, NULL, 2, '', NULL, ?, ?)`,
		FormatTime(baseTime), FormatTime(baseTime), FormatTime(baseTime),
		FormatTime(baseTime), FormatTime(baseTime), FormatTime(baseTime),
	)
	if err != nil {
		db.Close()
		t.Fatalf("seed v2 delivered notifications: %v", err)
	}
	if _, err := db.Exec("PRAGMA user_version = 2"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open v2 fixture with current migrations: %v", err)
	}
	defer st.Close()
	var version int
	if err := st.DB().QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(migrations) {
		t.Fatalf("version = %d, want %d", version, len(migrations))
	}
	var column string
	err = st.DB().QueryRow(`
		SELECT name FROM pragma_table_info('notifications') WHERE name = 'delivery_confirmed_at'`).Scan(&column)
	if err != nil || column != "delivery_confirmed_at" {
		t.Fatalf("delivery_confirmed_at column = %q, %v", column, err)
	}
	attempts := map[string]int{}
	rows, err := st.DB().Query(`SELECT id, attempts FROM notifications WHERE id IN ('old-fifth', 'old-second')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			t.Fatal(err)
		}
		attempts[id] = n
	}
	if attempts["old-fifth"] != 4 || attempts["old-second"] != 2 {
		t.Fatalf("legacy delivered attempts = %v, want fifth capped to 4 and second unchanged", attempts)
	}
}

func TestOpenRejectsCorruptDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agw.db")
	if err := os.WriteFile(path, []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Open(path)
	if err == nil {
		st.Close()
		t.Fatal("open corrupt database succeeded; want explicit error")
	}
}

func TestMigrationV1ToCurrentPreservesUserData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agw.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0]); err != nil {
		db.Close()
		t.Fatalf("apply v1 fixture: %v", err)
	}
	seed := []string{
		`INSERT INTO raw_signals (device_id, platform, observed_at, received_at, payload)
		 VALUES ('win-1', 'windows', '2026-01-01T00:00:00.000000Z', '2026-01-01T00:00:01.000000Z', '{"foregroundApp":"code.exe"}')`,
		`INSERT INTO devices (device_id, platform, first_seen_at, last_seen_at, last_observed_at, last_payload)
		 VALUES ('win-1', 'windows', '2026-01-01T00:00:01.000000Z', '2026-01-01T00:00:01.000000Z', '2026-01-01T00:00:00.000000Z', '{"foregroundApp":"code.exe"}')`,
		`INSERT INTO status_snapshots (computed_at, state, source, payload)
		 VALUES ('2026-01-01T00:00:02.000000Z', 'working', 'inferred', '{"state":"working"}')`,
		`INSERT INTO notifications (
		   id, source_agent, title, body, priority, delivery_policy, category, state,
		   target_device, deliver_after, expires_at, scheduled_for, delivered_at,
		   read_at, dismissed_at, attempts, last_error, metadata, created_at, updated_at
		 ) VALUES (
		   'n-1', 'agent-a', 'preserve me', 'sensitive body', 'normal', 'immediate', '', 'queued',
		   '', NULL, NULL, NULL, NULL, NULL, NULL, 0, '', '{"k":"v"}',
		   '2026-01-01T00:00:03.000000Z', '2026-01-01T00:00:03.000000Z'
		 )`,
		`INSERT INTO agents (agent_id, name, platform, description, capabilities, created_at, last_seen_at)
		 VALUES ('agent-a', 'Agent A', 'test', '', NULL, '2026-01-01T00:00:04.000000Z', '2026-01-01T00:00:04.000000Z')`,
		`INSERT INTO messages (id, from_agent, to_agent, subject, body, state, created_at, read_at, metadata)
		 VALUES ('m-1', 'agent-a', 'agent-b', 'subject', 'mailbox body', 'unread', '2026-01-01T00:00:05.000000Z', NULL, NULL)`,
		`PRAGMA user_version = 1`,
	}
	for _, q := range seed {
		if _, err := db.Exec(q); err != nil {
			db.Close()
			t.Fatalf("seed v1 fixture: %v\n%s", err, q)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open v1 fixture with current migrations: %v", err)
	}
	defer st.Close()
	var version int
	if err := st.DB().QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != len(migrations) {
		t.Fatalf("version = %d, want %d", version, len(migrations))
	}

	checks := []struct {
		name  string
		query string
		want  string
	}{
		{"raw signal payload", `SELECT payload FROM raw_signals WHERE device_id='win-1'`, `{"foregroundApp":"code.exe"}`},
		{"status snapshot", `SELECT state FROM status_snapshots`, "working"},
		{"notification title", `SELECT title FROM notifications WHERE id='n-1'`, "preserve me"},
		{"notification body", `SELECT body FROM notifications WHERE id='n-1'`, "sensitive body"},
		{"agent name", `SELECT name FROM agents WHERE agent_id='agent-a'`, "Agent A"},
		{"message body", `SELECT body FROM messages WHERE id='m-1'`, "mailbox body"},
	}
	for _, tc := range checks {
		var got string
		if err := st.DB().QueryRow(tc.query).Scan(&got); err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTimeFormatSortsChronologically(t *testing.T) {
	times := []time.Time{
		baseTime,
		baseTime.Add(time.Microsecond),
		baseTime.Add(time.Second),
		baseTime.Add(24 * time.Hour),
	}
	for i := 1; i < len(times); i++ {
		prev := FormatTime(times[i-1])
		cur := FormatTime(times[i])
		if !(prev < cur) {
			t.Errorf("FormatTime not sortable: %q !< %q", prev, cur)
		}
		parsed, err := ParseTime(cur)
		if err != nil || !parsed.Equal(times[i]) {
			t.Errorf("ParseTime(%q) = %v, %v; want %v", cur, parsed, err, times[i])
		}
	}
}

func TestSignalsRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	signals := []Signal{
		{DeviceID: "win-1", Platform: "windows", ObservedAt: baseTime.Add(-10 * time.Second),
			Payload: []byte(`{"idleSeconds":3}`)},
		{DeviceID: "android-1", Platform: "android", ObservedAt: baseTime.Add(-5 * time.Second),
			Payload: []byte(`{"idleSeconds":30}`)},
		{DeviceID: "win-1", Platform: "windows", ObservedAt: baseTime,
			Payload: []byte(`{"idleSeconds":1}`)},
	}
	if err := st.RecordSignals(ctx, signals); err != nil {
		t.Fatal(err)
	}

	latest, err := st.LatestSignals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest) != 2 {
		t.Fatalf("latest signals = %d, want 2", len(latest))
	}
	if latest[0].DeviceID != "win-1" || string(latest[0].Payload) != `{"idleSeconds":1}` {
		t.Errorf("latest[0] = %+v, want newest win-1", latest[0])
	}

	one, err := st.LatestSignalForDevice(ctx, "android-1")
	if err != nil {
		t.Fatal(err)
	}
	if one.DeviceID != "android-1" || !one.ObservedAt.Equal(baseTime.Add(-5*time.Second)) {
		t.Errorf("latest android = %+v", one)
	}
	if _, err := st.LatestSignalForDevice(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing device error = %v, want ErrNotFound", err)
	}

	recent, err := st.RecentSignals(ctx, "win-1", baseTime.Add(-1*time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 2 {
		t.Fatalf("recent = %d, want 2", len(recent))
	}
	if recent[0].DeviceID != "win-1" || !recent[0].ObservedAt.Equal(baseTime) {
		t.Errorf("recent should be newest first: %+v", recent)
	}

	devices, err := st.ListDevices(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 {
		t.Fatalf("devices = %d, want 2", len(devices))
	}
	if devices[0].DeviceID != "win-1" {
		t.Errorf("devices[0] = %q, want win-1 (most recent)", devices[0].DeviceID)
	}

	n, err := st.PruneSignals(ctx, baseTime.Add(-1*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("pruned = %d, want 2", n)
	}
}

func TestExplicitStateLifecycle(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.ActiveExplicitState(ctx, baseTime); !errors.Is(err, ErrNotFound) {
		t.Fatalf("initial error = %v, want ErrNotFound", err)
	}

	until := baseTime.Add(time.Hour)
	first, err := st.SetExplicitState(ctx, ExplicitState{
		Agent: "user", State: "deep_focus", Interruptibility: 0.1, Note: "写方案", Until: &until,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == "" {
		t.Error("expected generated id")
	}
	active, err := st.ActiveExplicitState(ctx, baseTime)
	if err != nil {
		t.Fatal(err)
	}
	if active.State != "deep_focus" || active.Note != "写方案" || active.Until == nil {
		t.Errorf("active = %+v", active)
	}

	// 设置新状态会清除旧的。
	secondUntil := baseTime.Add(30 * time.Minute)
	second, err := st.SetExplicitState(ctx, ExplicitState{Agent: "agent:x", State: "working", Interruptibility: 0.5, Until: &secondUntil})
	if err != nil {
		t.Fatal(err)
	}
	active, err = st.ActiveExplicitState(ctx, baseTime)
	if err != nil {
		t.Fatal(err)
	}
	if active.ID != second.ID || active.State != "working" || active.Until == nil {
		t.Errorf("active after replace = %+v", active)
	}
	if active.ID == first.ID {
		t.Error("old state should be cleared")
	}

	// 过期状态不再有效。
	if _, err := st.ActiveExplicitState(ctx, baseTime.Add(2*time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("expired lookup error = %v, want ErrNotFound", err)
	}

	if n, err := st.ClearExplicitState(ctx, baseTime); err != nil || n != 1 {
		t.Errorf("clear = %d, %v; want 1, nil", n, err)
	}
	if _, err := st.ActiveExplicitState(ctx, baseTime); !errors.Is(err, ErrNotFound) {
		t.Errorf("after clear error = %v, want ErrNotFound", err)
	}
}

func TestFocusTimerLifecycle(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	first, err := st.StartFocusTimer(ctx, FocusTimer{Label: "写代码", DurationSeconds: 1800})
	if err != nil {
		t.Fatal(err)
	}
	if !first.ExpectedEndAt.Equal(baseTime.Add(30 * time.Minute)) {
		t.Errorf("expected end = %v", first.ExpectedEndAt)
	}
	active, err := st.ActiveFocusTimer(ctx, baseTime.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if active.ID != first.ID {
		t.Errorf("active id = %q, want %q", active.ID, first.ID)
	}

	// 新计时器会取消旧的。
	second, err := st.StartFocusTimer(ctx, FocusTimer{Label: "第二个", DurationSeconds: 600})
	if err != nil {
		t.Fatal(err)
	}
	active, err = st.ActiveFocusTimer(ctx, baseTime.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if active.ID != second.ID {
		t.Errorf("active id = %q, want second %q", active.ID, second.ID)
	}
	old, err := st.GetFocusTimer(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if old.State != "cancelled" || old.EndedAt == nil {
		t.Errorf("old timer = %+v, want cancelled", old)
	}

	// 到期后 finish 并消失。
	if _, err := st.FinishDueFocusTimers(ctx, baseTime.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ActiveFocusTimer(ctx, baseTime.Add(20*time.Minute)); !errors.Is(err, ErrNotFound) {
		t.Errorf("active after finish error = %v, want ErrNotFound", err)
	}
	done, err := st.GetFocusTimer(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.State != "completed" {
		t.Errorf("state = %q, want completed", done.State)
	}

	list, err := st.ListFocusTimers(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("list = %d, want 2", len(list))
	}
}

func TestNotificationCRUD(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	n, err := st.CreateNotification(ctx, Notification{
		SourceAgent: "grok", Title: "任务完成", Body: "报告已生成",
		Priority: PriorityNormal, DeliveryPolicy: PolicyNextBreakpoint,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n.ID == "" || n.State != NotificationQueued {
		t.Fatalf("created = %+v", n)
	}
	got, err := st.GetNotification(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Title != "任务完成" || !got.CreatedAt.Equal(baseTime) {
		t.Errorf("got = %+v", got)
	}

	got.State = NotificationRead
	got.DeliveryConfirmedAt = ptrTime(baseTime.Add(30 * time.Second))
	got.ReadAt = ptrTime(baseTime.Add(time.Minute))
	got.UpdatedAt = baseTime.Add(time.Minute)
	if err := st.UpdateNotification(ctx, *got); err != nil {
		t.Fatal(err)
	}
	again, err := st.GetNotification(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.State != NotificationRead || again.ReadAt == nil || again.DeliveryConfirmedAt == nil {
		t.Errorf("updated = %+v", again)
	}

	if _, err := st.GetNotification(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing error = %v, want ErrNotFound", err)
	}

	if err := st.DeleteNotification(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GetNotification(ctx, n.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete error = %v, want ErrNotFound", err)
	}
}

func TestClaimNotifications(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	mustCreate := func(in Notification) Notification {
		t.Helper()
		n, err := st.CreateNotification(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	urgent := mustCreate(Notification{SourceAgent: "a", Title: "urgent", Priority: PriorityUrgent, DeliveryPolicy: PolicyImmediate})
	normal := mustCreate(Notification{SourceAgent: "a", Title: "normal", Priority: PriorityNormal, DeliveryPolicy: PolicyNextBreakpoint})
	low := mustCreate(Notification{SourceAgent: "a", Title: "low", Priority: PriorityLow, DeliveryPolicy: PolicyBatch})
	mustCreate(Notification{SourceAgent: "a", Title: "future", Priority: PriorityUrgent,
		DeliveryPolicy: PolicyImmediate, DeliverAfter: ptrTime(baseTime.Add(time.Hour))})
	mustCreate(Notification{SourceAgent: "a", Title: "expired", Priority: PriorityUrgent,
		DeliveryPolicy: PolicyImmediate, ExpiresAt: ptrTime(baseTime.Add(-time.Minute))})
	mustCreate(Notification{SourceAgent: "a", Title: "other-device", Priority: PriorityUrgent,
		DeliveryPolicy: PolicyImmediate, TargetDevice: "android-1"})

	// 只允许 normal：应只拿到 normal。
	claimed, err := st.ClaimNotifications(ctx, baseTime, "win-1", 10, func(n Notification) bool {
		return n.Priority == PriorityNormal
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].ID != normal.ID {
		t.Fatalf("claimed = %+v, want normal only", claimed)
	}
	if claimed[0].State != NotificationDelivered || claimed[0].DeliveredAt == nil || claimed[0].Attempts != 1 {
		t.Errorf("claimed notification = %+v", claimed[0])
	}

	// 剩余按优先级 urgent > low 且不重复领取。
	claimed, err = st.ClaimNotifications(ctx, baseTime, "win-1", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 2 {
		t.Fatalf("second claim = %d, want 2 (%+v)", len(claimed), claimed)
	}
	if claimed[0].ID != urgent.ID || claimed[1].ID != low.ID {
		t.Errorf("order = %q, %q; want urgent, low", claimed[0].Title, claimed[1].Title)
	}
	if claimed[0].Attempts != 1 {
		t.Errorf("urgent attempts = %d, want 1", claimed[0].Attempts)
	}

	// 第三次应拿不到任何东西。
	claimed, err = st.ClaimNotifications(ctx, baseTime, "win-1", 10, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 0 {
		t.Fatalf("third claim = %+v, want empty", claimed)
	}

	// 过期清理。
	if n, err := st.ExpireNotifications(ctx, baseTime); err != nil || n != 1 {
		t.Errorf("expire = %d, %v; want 1, nil", n, err)
	}
}

func TestClaimNotificationsScansPastHeldCandidates(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	for i := 0; i < 500; i++ {
		if _, err := st.CreateNotification(ctx, Notification{
			SourceAgent: "a", Title: "held batch", Priority: PriorityHigh, DeliveryPolicy: PolicyBatch,
			CreatedAt: baseTime.Add(time.Duration(i) * time.Millisecond),
		}); err != nil {
			t.Fatal(err)
		}
	}
	eligible, err := st.CreateNotification(ctx, Notification{
		SourceAgent: "a", Title: "eligible immediate", Priority: PriorityNormal, DeliveryPolicy: PolicyImmediate,
		CreatedAt: baseTime.Add(time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}

	claimed, err := st.ClaimNotifications(ctx, baseTime, "win-1", 1, func(n Notification) bool {
		return n.DeliveryPolicy == PolicyImmediate
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(claimed) != 1 || claimed[0].ID != eligible.ID {
		t.Fatalf("claimed = %+v, want eligible notification behind 500 held batches", claimed)
	}
}

func TestAgentsAndMailbox(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.GetAgent(ctx, "grok"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("initial agent error = %v", err)
	}
	a, err := st.UpsertAgent(ctx, Agent{AgentID: "grok", Name: "Grok Bot", Platform: "mcp",
		Description: "x", Capabilities: []byte(`["notify"]`)})
	if err != nil {
		t.Fatal(err)
	}
	if a.Name != "Grok Bot" || string(a.Capabilities) != `["notify"]` {
		t.Errorf("agent = %+v", a)
	}
	later := baseTime.Add(time.Hour)
	st.SetClock(func() time.Time { return later })
	updated, err := st.UpsertAgent(ctx, Agent{AgentID: "grok", Name: "Grok", Platform: "mcp"})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.CreatedAt.Equal(baseTime) {
		t.Errorf("createdAt changed to %v, want preserved", updated.CreatedAt)
	}
	if !updated.LastSeenAt.Equal(later) {
		t.Errorf("lastSeenAt = %v", updated.LastSeenAt)
	}

	list, err := st.ListAgents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("agents = %d", len(list))
	}

	msg, err := st.CreateMessage(ctx, Message{FromAgent: "user", ToAgent: "grok", Body: "帮我看看"})
	if err != nil {
		t.Fatal(err)
	}
	if msg.State != "unread" {
		t.Errorf("state = %q, want unread", msg.State)
	}
	inbox, err := st.ListInbox(ctx, "grok", true, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 1 || inbox[0].ID != msg.ID {
		t.Fatalf("inbox = %+v", inbox)
	}
	unreadCount, err := st.CountUnreadInbox(ctx, "grok")
	if err != nil || unreadCount != 1 {
		t.Fatalf("CountUnreadInbox = %d, %v; want 1", unreadCount, err)
	}
	acked, err := st.AckMessage(ctx, msg.ID, later)
	if err != nil {
		t.Fatal(err)
	}
	if acked.State != "read" || acked.ReadAt == nil {
		t.Errorf("acked = %+v", acked)
	}
	inbox, err = st.ListInbox(ctx, "grok", true, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 0 {
		t.Errorf("unread inbox = %+v, want empty", inbox)
	}
	// 幂等。
	if _, err := st.AckMessage(ctx, msg.ID, later); err != nil {
		t.Errorf("re-ack: %v", err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestStatusSnapshotsAndNotificationCount(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.LatestStatusSnapshot(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("initial snapshot error = %v, want ErrNotFound", err)
	}
	if _, err := st.SaveStatusSnapshot(ctx, StatusSnapshot{
		ComputedAt: baseTime, State: "working", Source: "inferred", Payload: []byte(`{"state":"working"}`),
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := st.LatestStatusSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "working" || string(snap.Payload) != `{"state":"working"}` {
		t.Errorf("snapshot = %+v", snap)
	}

	if _, err := st.CreateNotification(ctx, Notification{
		SourceAgent: "a", Title: "u", Priority: PriorityUrgent, DeliveryPolicy: PolicyImmediate,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateNotification(ctx, Notification{
		SourceAgent: "b", Title: "n", Priority: PriorityNormal, DeliveryPolicy: PolicyBatch,
	}); err != nil {
		t.Fatal(err)
	}
	all, err := st.CountNotifications(ctx, NotificationFilter{States: []string{NotificationQueued}})
	if err != nil || all != 2 {
		t.Fatalf("count all = %d, %v; want 2", all, err)
	}
	urgent, err := st.CountNotifications(ctx, NotificationFilter{Priorities: []string{PriorityUrgent}})
	if err != nil || urgent != 1 {
		t.Fatalf("count urgent = %d, %v; want 1", urgent, err)
	}
	filtered, err := st.ListNotifications(ctx, NotificationFilter{Priorities: []string{PriorityNormal}})
	if err != nil || len(filtered) != 1 || filtered[0].SourceAgent != "b" {
		t.Fatalf("filtered = %+v, %v", filtered, err)
	}
	if err := st.TouchAgent(ctx, "nobody", baseTime); err != nil {
		t.Errorf("touch missing agent: %v", err)
	}
}
