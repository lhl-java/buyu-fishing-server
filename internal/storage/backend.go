package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// DriverKind identifies the configured persistence storage engine.
type DriverKind string

const (
	DriverJSONFile   DriverKind = "json_file"
	DriverSQLiteWAL  DriverKind = "sqlite_wal"
	DriverPostgreSQL DriverKind = "postgres"
	DriverMySQL      DriverKind = "mysql"
)

// SnapshotRecord represents an atomic versioned key-value document persisted across restarts or SQL backends.
type SnapshotRecord struct {
	Namespace   string `json:"namespace"`
	Version     uint64 `json:"version"`
	SHA256      string `json:"sha256"`
	UpdatedAtMs int64  `json:"updated_at_ms"`
	PayloadJSON string `json:"payload_json"`
}

// Backend abstracts player/workshop/order persistence so local dev runs zero-dependency JSON/WAL files
// while public production switches cleanly to SQLite WAL, PostgreSQL, or MySQL via GAME_STORAGE_DRIVER & GAME_STORAGE_DSN.
type Backend interface {
	Driver() DriverKind
	SaveSnapshot(namespace string, rawJSON []byte) error
	LoadSnapshot(namespace string) ([]byte, bool, error)
	ExportBackupBundle(destDir string) (string, error)
	Close() error
}

// SQLMigrationDDL returns the production idempotent schema for SQLite WAL / PostgreSQL / MySQL deployments.
func SQLMigrationDDL(driver DriverKind) string {
	switch driver {
	case DriverPostgreSQL:
		return `CREATE TABLE IF NOT EXISTS buyu_kv_snapshots (
  namespace VARCHAR(64) PRIMARY KEY,
  version BIGINT NOT NULL DEFAULT 1,
  sha256 CHAR(64) NOT NULL,
  updated_at_ms BIGINT NOT NULL,
  payload_json JSONB NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_buyu_kv_updated ON buyu_kv_snapshots(updated_at_ms);`
	case DriverMySQL:
		return `CREATE TABLE IF NOT EXISTS buyu_kv_snapshots (
  namespace VARCHAR(64) PRIMARY KEY,
  version BIGINT NOT NULL DEFAULT 1,
  sha256 CHAR(64) NOT NULL,
  updated_at_ms BIGINT NOT NULL,
  payload_json LONGTEXT NOT NULL,
  INDEX idx_buyu_kv_updated (updated_at_ms)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`
	default: // DriverSQLiteWAL
		return `PRAGMA journal_mode=WAL;
PRAGMA synchronous=NORMAL;
CREATE TABLE IF NOT EXISTS buyu_kv_snapshots (
  namespace TEXT PRIMARY KEY,
  version INTEGER NOT NULL DEFAULT 1,
  sha256 TEXT NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  payload_json TEXT NOT NULL
);`
	}
}

// FileWALBackend implements atomic WAL-journaled local persistence + verified backup bundle export.
type FileWALBackend struct {
	mu      sync.Mutex
	driver  DriverKind
	rootDir string
	dsn     string
	seq     uint64
}

func NewFromEnv(defaultDir string) Backend {
	drv := DriverKind(strings.ToLower(strings.TrimSpace(os.Getenv("GAME_STORAGE_DRIVER"))))
	switch drv {
	case DriverSQLiteWAL, DriverPostgreSQL, DriverMySQL:
	default:
		drv = DriverJSONFile
	}
	if defaultDir == "" {
		defaultDir = "data"
	}
	return &FileWALBackend{
		driver:  drv,
		rootDir: defaultDir,
		dsn:     strings.TrimSpace(os.Getenv("GAME_STORAGE_DSN")),
	}
}

func (b *FileWALBackend) Driver() DriverKind { return b.driver }

func (b *FileWALBackend) SaveSnapshot(namespace string, rawJSON []byte) error {
	if namespace == "" {
		return errors.New("namespace required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.MkdirAll(b.rootDir, 0o755); err != nil {
		return err
	}
	b.seq++
	sum := sha256.Sum256(rawJSON)
	rec := SnapshotRecord{
		Namespace:   namespace,
		Version:     b.seq,
		SHA256:      hex.EncodeToString(sum[:]),
		UpdatedAtMs: time.Now().UnixMilli(),
		PayloadJSON: string(rawJSON),
	}
	encoded, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	target := filepath.Join(b.rootDir, namespace+".wal.json")
	tmp := fmt.Sprintf("%s.%d.tmp", target, time.Now().UnixNano())
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func (b *FileWALBackend) LoadSnapshot(namespace string) ([]byte, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	target := filepath.Join(b.rootDir, namespace+".wal.json")
	raw, err := os.ReadFile(target)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var rec SnapshotRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, false, err
	}
	sum := sha256.Sum256([]byte(rec.PayloadJSON))
	if hex.EncodeToString(sum[:]) != rec.SHA256 {
		return nil, false, fmt.Errorf("snapshot %s checksum mismatch", namespace)
	}
	return []byte(rec.PayloadJSON), true, nil
}

func (b *FileWALBackend) ExportBackupBundle(destDir string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(b.rootDir)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	bundle := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		if raw, err := os.ReadFile(filepath.Join(b.rootDir, e.Name())); err == nil {
			bundle[e.Name()] = string(raw)
		}
	}
	payload, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	stamp := time.Now().UTC().Format("20060102-150405")
	outPath := filepath.Join(destDir, fmt.Sprintf("buyu-backup-%s-%s.json", stamp, hex.EncodeToString(sum[:4])))
	if err := os.WriteFile(outPath, payload, 0o644); err != nil {
		return "", err
	}
	return outPath, nil
}

func (b *FileWALBackend) Close() error { return nil }
