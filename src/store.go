package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
)

const keySize = 32

type configStore struct {
	db      *sql.DB
	keyPath string
	cipher  cipher.AEAD
}

func openConfigStore(ctx context.Context, dataDir string) (*configStore, config, error) {
	path, err := filepath.Abs(filepath.Join(dataDir, "config.db"))
	if err != nil {
		return nil, config{}, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, config{}, err
	}
	chmodErr := file.Chmod(0600)
	closeErr := file.Close()
	if err := errors.Join(chmodErr, closeErr); err != nil {
		return nil, config{}, err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=5000&_txlock=immediate"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, config{}, err
	}
	db.SetMaxOpenConns(1)
	store := &configStore{db: db, keyPath: filepath.Join(dataDir, "config.key")}
	cfg, err := store.initialize(ctx)
	if err != nil {
		db.Close()
		return nil, config{}, err
	}
	return store, cfg, nil
}

func (s *configStore) initialize(ctx context.Context) (config, error) {
	_, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			username TEXT NOT NULL,
			password_ciphertext BLOB NOT NULL,
			carrier TEXT NOT NULL,
			interval_seconds INTEGER NOT NULL
		);
		CREATE TABLE IF NOT EXISTS detection_schedule (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			start TEXT NOT NULL,
			end TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS login_retry (
			username TEXT PRIMARY KEY,
			failures INTEGER NOT NULL DEFAULT 0,
			retry_at INTEGER NOT NULL DEFAULT 0,
			locked_until INTEGER NOT NULL DEFAULT 0,
			pending INTEGER NOT NULL DEFAULT 0,
			prefer_ip INTEGER NOT NULL DEFAULT 0
		)`)
	if err != nil {
		return config{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return config{}, err
	}
	defer tx.Rollback()
	var hasRoute bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM pragma_table_info('login_retry') WHERE name = 'prefer_ip')
	`).Scan(&hasRoute); err != nil {
		return config{}, err
	}
	if !hasRoute {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE login_retry ADD COLUMN prefer_ip INTEGER NOT NULL DEFAULT 0"); err != nil {
			return config{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return config{}, err
	}
	var stored config
	var encrypted []byte
	err = s.db.QueryRowContext(ctx, `
		SELECT username, password_ciphertext, carrier, interval_seconds,
			COALESCE(detection_schedule.start, ''), COALESCE(detection_schedule.end, '')
		FROM settings LEFT JOIN detection_schedule ON detection_schedule.id = settings.id
		WHERE settings.id = 1`).Scan(&stored.Username, &encrypted, &stored.Carrier, &stored.Interval,
		&stored.Schedule.Start, &stored.Schedule.End)
	empty := errors.Is(err, sql.ErrNoRows)
	if err != nil && !empty {
		return config{}, err
	}
	if !stored.Schedule.valid() {
		return config{}, errors.New("SQLite 中的暂停检测时段无效")
	}
	s.cipher, err = openCipher(s.keyPath, empty)
	if !empty && errors.Is(err, os.ErrNotExist) {
		return stored, nil
	}
	if err != nil {
		return config{}, err
	}
	if empty {
		return config{Interval: defaultInterval}, nil
	}
	if len(encrypted) == 0 {
		return stored, nil
	}
	nonceSize := s.cipher.NonceSize()
	if len(encrypted) < nonceSize {
		return config{}, errors.New("SQLite 中的密码密文不完整")
	}
	plaintext, err := s.cipher.Open(nil, encrypted[:nonceSize], encrypted[nonceSize:], nil)
	if err != nil {
		return config{}, errors.New("无法解密 SQLite 中的密码，请检查加密密钥")
	}
	stored.Password = string(plaintext)
	if message := stored.validate(); message != "" {
		return config{}, errors.New(message)
	}
	return stored, nil
}

func (s *configStore) save(ctx context.Context, cfg config) error {
	if s.cipher == nil {
		// 记录密码需要重设，确保写入新密钥后即使进程中断也能恢复。
		if _, err := s.db.ExecContext(ctx, `UPDATE settings SET password_ciphertext = X'' WHERE id = 1`); err != nil {
			return err
		}
		var err error
		s.cipher, err = openCipher(s.keyPath, true)
		if err != nil {
			return err
		}
	}
	nonce := make([]byte, s.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := s.cipher.Seal(nonce, nonce, []byte(cfg.Password), nil)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO settings (id, username, password_ciphertext, carrier, interval_seconds)
		VALUES (1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET username = excluded.username,
		password_ciphertext = excluded.password_ciphertext,
		carrier = excluded.carrier, interval_seconds = excluded.interval_seconds`,
		cfg.Username, sealed, cfg.Carrier, cfg.Interval)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO detection_schedule (id, start, end) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET start = excluded.start, end = excluded.end`,
		cfg.Schedule.Start, cfg.Schedule.End)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *configStore) setInterval(ctx context.Context, interval int) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (id, username, password_ciphertext, carrier, interval_seconds)
		VALUES (1, '', X'', '', ?)
		ON CONFLICT(id) DO UPDATE SET interval_seconds = excluded.interval_seconds`, interval)
	return err
}

func openCipher(path string, createIfMissing bool) (cipher.AEAD, error) {
	key, err := readKey(path)
	if createIfMissing && errors.Is(err, os.ErrNotExist) {
		if err := createKey(path); err != nil {
			return nil, fmt.Errorf("创建加密密钥失败，%w", err)
		}
		key, err = readKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("读取加密密钥失败，%w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func readKey(path string) ([]byte, error) {
	key, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer key.Close()
	info, err := key.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != keySize {
		return nil, errors.New("密钥文件须包含 32 字节，且仅允许所有者访问")
	}
	data := make([]byte, keySize)
	if _, err := key.ReadAt(data, 0); err != nil {
		return nil, err
	}
	return data, nil
}

func createKey(path string) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".config-key-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	if _, err := file.Write(key); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := os.Link(file.Name(), path); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
