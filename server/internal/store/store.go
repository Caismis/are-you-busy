package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var (
	// ErrNotFound 表示查询的记录不存在。
	ErrNotFound = errors.New("store: not found")
	// ErrConflict 表示唯一约束冲突。
	ErrConflict = errors.New("store: conflict")
)

// timeLayout 是写入 SQLite 的时间格式。
//
// 固定宽度（微秒补零）+ UTC，保证 TEXT 列的字典序 == 时间序。
// 不能用 time.RFC3339Nano：它会去掉末尾 0，导致 ".1Z" 排在 "Z" 前面。
const timeLayout = "2006-01-02T15:04:05.000000Z07:00"

// Store 是 SQLite 持久化入口。并发安全，可被多个 goroutine 共享。
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// Open 打开（必要时创建）位于 path 的 SQLite 数据库，并执行迁移。
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("store: empty database path")
	}
	path = filepath.Clean(path)
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("store: create data dir: %w", err)
		}
	}
	dsn := "file:" + path +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)"
	st, err := open(dsn)
	if err != nil {
		return nil, err
	}
	if err := restrictDatabaseFiles(path); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// restrictDatabaseFiles 把 SQLite 主库和 WAL 侧车文件收紧到 owner-only。
// 库存有前台应用、通知正文和 Agent 凭证 hash；默认 umask 产生的 0644 会让同机
// 其他用户直接读到这些隐私数据。WAL/SHM 在第一次迁移写入后已经存在；不存在时跳过，
// 下次启动 Open 会再次收紧。
func restrictDatabaseFiles(path string) error {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("store: stat database file %q: %w", p, err)
		}
		if err := os.Chmod(p, 0o600); err != nil {
			return fmt.Errorf("store: restrict database file %q permissions: %w", p, err)
		}
	}
	return nil
}

var memoryCounter atomic.Uint64

// OpenMemory 打开一个进程内临时数据库，仅供测试或演示使用。
func OpenMemory() (*Store, error) {
	name := fmt.Sprintf("agw-mem-%d-%d", os.Getpid(), memoryCounter.Add(1))
	dsn := "file:" + name +
		"?mode=memory&cache=shared" +
		"&_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(1)"
	return open(dsn)
}

func open(dsn string) (*Store, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open sqlite: %w", err)
	}
	// 单写者模型：SQLite 写操作本身串行，限制为单连接可彻底避免 SQLITE_BUSY。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	s := &Store{db: db, now: time.Now}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: ping sqlite: %w", err)
	}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close 关闭数据库。
func (s *Store) Close() error { return s.db.Close() }

// DB 返回底层连接，供诊断或迁移脚本使用。业务代码应优先使用本包的方法。
func (s *Store) DB() *sql.DB { return s.db }

// Now 返回当前 UTC 时间（可被 SetClock 替换）。
func (s *Store) Now() time.Time { return s.now().UTC() }

// SetClock 注入自定义时钟，传 nil 恢复系统时钟。
func (s *Store) SetClock(fn func() time.Time) {
	if fn == nil {
		s.now = time.Now
		return
	}
	s.now = fn
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("store: read schema version: %w", err)
	}
	if version > len(migrations) {
		return fmt.Errorf("store: database schema v%d is newer than supported v%d", version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("store: begin migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: migration %d failed: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", i+1)); err != nil {
			tx.Rollback()
			return fmt.Errorf("store: set schema version %d: %w", i+1, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("store: commit migration %d: %w", i+1, err)
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// 时间与扫描辅助
// ---------------------------------------------------------------------------

// FormatTime 把时间格式化为存储格式（UTC、固定宽度）。
func FormatTime(t time.Time) string { return t.UTC().Format(timeLayout) }

func formatTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return FormatTime(*t)
}

// ParseTime 解析存储格式或一般 RFC3339 时间。
func ParseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("store: parse time %q: %w", s, err)
	}
	return t.UTC(), nil
}

func scanTime(s string) (time.Time, error) { return ParseTime(s) }

func scanTimePtr(ns sql.NullString) (*time.Time, error) {
	if !ns.Valid || ns.String == "" {
		return nil, nil
	}
	t, err := scanTime(ns.String)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

func scanJSON(ns sql.NullString) []byte {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	return []byte(ns.String)
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed")
}

func notFoundOr(err error, what, id string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s %q", ErrNotFound, what, id)
	}
	return err
}
