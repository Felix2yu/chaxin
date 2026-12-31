package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

// dbFileName 是数据目录下的 SQLite 文件名，Open 与 OpenForExport 共用同一解析口径。
const dbFileName = "chaxin.db"

func Open(dataDir string) (*Store, error) {
	if err := ensureDir(dataDir); err != nil {
		return nil, err
	}
	// 显式限制页缓存（8 MiB）并在 WAL 约 2 MiB 时触发检查点，避免现代c SQLite
	// 的堆外页缓存随写入量持续增长；journal_mode / busy_timeout 保持原有语义。
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)"+
		"&_pragma=cache_size(-8000)&_pragma=wal_autocheckpoint(512)",
		filepath.Join(dataDir, dbFileName))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// 应用多为低频写入，连接闲置一段时间后回收，释放 SQLite 驱动侧的堆外内存。
	db.SetConnMaxIdleTime(10 * time.Minute)
	if err := db.Ping(); err != nil {
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, err
	}
	return s, nil
}

// OpenForExport 打开数据库用于外部备份工具（docker exec `chaxin backup`）导出，
// 与 Open 的区别只有一点：不创建目录、不执行迁移。
//
// 表结构升级只应由应用主进程执行，一个"顺手打开数据库"的导出进程不该改 schema。
// 数据文件不存在时直接报错——导出进程绝不新建空库。
// DSN 刻意不设 journal_mode：导出连接不得改写库头部；已有的 WAL 数据照常读取。
func OpenForExport(dataDir string) (*Store, error) {
	path := filepath.Join(dataDir, dbFileName)
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("数据文件不可用: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// 导出是顺序读，一条连接足够，避免多余连接各自开 -shm 句柄。
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS settings (
			key   TEXT PRIMARY KEY,
			value TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS repos (
			id               INTEGER PRIMARY KEY AUTOINCREMENT,
			full_name        TEXT NOT NULL UNIQUE,
			owner            TEXT NOT NULL,
			repo             TEXT NOT NULL,
			description      TEXT,
			language         TEXT,
			stargazers_count INTEGER NOT NULL DEFAULT 0,
			html_url         TEXT,
			monitored        INTEGER NOT NULL DEFAULT 0,
			last_known_tag   TEXT,
			last_checked_at  DATETIME,
			created_at       DATETIME NOT NULL DEFAULT (datetime('now'))
		)`, `CREATE TABLE IF NOT EXISTS notifications (
			id           INTEGER PRIMARY KEY AUTOINCREMENT,
			repo_id      INTEGER NOT NULL,
			full_name    TEXT NOT NULL,
			tag          TEXT NOT NULL,
			release_url  TEXT,
			released_at  DATETIME,
			sent_at      DATETIME NOT NULL DEFAULT (datetime('now')),
			status       TEXT NOT NULL,
			error        TEXT,
			release_body TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_notifications_repo ON notifications(repo_id)`,
		`CREATE INDEX IF NOT EXISTS idx_repos_monitored ON repos(monitored)`,
		schemaRepoPlatforms,
	}
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	// 兼容旧数据库：为已存在的表补充新列
	if err := ensureColumn(s.db, "notifications", "release_body", "TEXT"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "notifications", "release_body_translated", "TEXT"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "repos", "source", "TEXT NOT NULL DEFAULT 'manual'"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	// pinned 标记用户显式手动添加（未被 Star 确认）的仓库，同步清理时保留。
	// 旧库中 source 列由迁移默认值补充为 manual，pinned 为 0，可被同步清理修正。
	if err := ensureColumn(s.db, "repos", "pinned", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "repos", "ignore_pattern", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "repos", "latest_tag", "TEXT"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "repos", "latest_release_url", "TEXT"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "repos", "latest_release_body", "TEXT"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	if err := ensureColumn(s.db, "repos", "latest_release_at", "DATETIME"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	// track_tags 标记仓库是否开启「无 Release 时回退用 tag 作为版本来源」的监控。
	if err := ensureColumn(s.db, "repos", "track_tags", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	// 迁移旧数据：将单一 last_known_tag 归入 default 平台，作为首次平台化检查的基线。
	// INSERT OR IGNORE 保证幂等，重复启动不会覆盖已有平台记录。
	if _, err := s.db.Exec(`INSERT OR IGNORE INTO repo_platforms (repo_id, platform, tag)
		SELECT id, 'default', last_known_tag FROM repos
		WHERE last_known_tag IS NOT NULL AND last_known_tag != ''`); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// ensureColumn 检查表中是否存在指定列，不存在则补充（用于对已建表做轻量迁移）。
func ensureColumn(db *sql.DB, table, column, decl string) error {
	rows, err := db.Query(fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt any
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, decl))
	return err
}

func ensureDir(dir string) error {
	return os.MkdirAll(dir, 0o755)
}
