package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
)

const keySize = 32

type configStore struct {
	db     *sql.DB
	cipher cipher.AEAD
}

func openConfigStore(ctx context.Context, dataDir, keyPath string) (*configStore, config, error) {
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
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "_busy_timeout=5000"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, config{}, err
	}
	db.SetMaxOpenConns(1)
	store := &configStore{db: db}
	cfg, err := store.initialize(ctx, filepath.Join(dataDir, "config.json"), keyPath)
	if err != nil {
		db.Close()
		return nil, config{}, err
	}
	return store, cfg, nil
}

func (s *configStore) initialize(ctx context.Context, legacyPath, keyPath string) (config, error) {
	_, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS settings (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			username TEXT NOT NULL,
			password_ciphertext BLOB NOT NULL,
			carrier TEXT NOT NULL,
			interval_seconds INTEGER NOT NULL
		)`)
	if err != nil {
		return config{}, err
	}
	var stored config
	var encrypted []byte
	err = s.db.QueryRowContext(ctx, `
		SELECT username, password_ciphertext, carrier, interval_seconds
		FROM settings WHERE id = 1`).Scan(&stored.Username, &encrypted, &stored.Carrier, &stored.Interval)
	empty := errors.Is(err, sql.ErrNoRows)
	if err != nil && !empty {
		return config{}, err
	}
	key, err := readKey(keyPath)
	if empty && errors.Is(err, os.ErrNotExist) {
		if err := createKey(keyPath); err != nil {
			return config{}, fmt.Errorf("创建加密密钥失败，%w", err)
		}
		key, err = readKey(keyPath)
	}
	if err != nil {
		return config{}, fmt.Errorf("读取加密密钥失败，%w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return config{}, err
	}
	s.cipher, err = cipher.NewGCM(block)
	if err != nil {
		return config{}, err
	}
	if empty {
		stored.Interval = 60
	} else {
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
	}

	data, err := os.ReadFile(legacyPath)
	if errors.Is(err, os.ErrNotExist) {
		return stored, nil
	}
	if err != nil {
		return config{}, err
	}
	var legacy config
	if err := json.Unmarshal(data, &legacy); err != nil {
		return config{}, errors.New("无法解析旧版 config.json")
	}
	if message := legacy.validate(); message != "" {
		return config{}, errors.New(message)
	}
	if empty {
		if err := s.save(ctx, legacy); err != nil {
			return config{}, fmt.Errorf("迁移校园网设置失败，%w", err)
		}
	} else if stored != legacy {
		return config{}, errors.New("SQLite 与旧版 config.json 的设置不同，请确认要保留的设置")
	}
	if err := os.Remove(legacyPath); err != nil {
		return config{}, fmt.Errorf("移除旧版 config.json 失败，%w", err)
	}
	return legacy, nil
}

func (s *configStore) save(ctx context.Context, cfg config) error {
	nonce := make([]byte, s.cipher.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := s.cipher.Seal(nonce, nonce, []byte(cfg.Password), nil)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (id, username, password_ciphertext, carrier, interval_seconds)
		VALUES (1, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET username = excluded.username,
		password_ciphertext = excluded.password_ciphertext,
		carrier = excluded.carrier, interval_seconds = excluded.interval_seconds`,
		cfg.Username, sealed, cfg.Carrier, cfg.Interval)
	return err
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
