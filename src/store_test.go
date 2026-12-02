package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsMigrateAndReplacePassword(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dataDir, keyDir := t.TempDir(), t.TempDir()
	legacyPath := filepath.Join(dataDir, "config.json")
	databasePath := filepath.Join(dataDir, "config.db")
	keyPath := filepath.Join(keyDir, "config.key")
	before := config{Username: "test-account", Password: "original-password-密碼", Carrier: "@dx", Interval: 30}
	raw, err := json.Marshal(before)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := openSettings(ctx, dataDir, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.store.db.Close() })
	if cfg, _, _ := s.current(); cfg != before {
		t.Fatal("迁移后设置与旧文件不同")
	}
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("旧版配置文件仍然存在", err)
	}
	for _, path := range []string{databasePath, keyPath} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("数据库或密钥的权限不是 0600", err, path)
		}
	}

	form := url.Values{"username": {before.Username}, "carrier": {before.Carrier}, "interval": {"45"}}
	if message, err := s.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	if cfg, _, _ := s.current(); cfg.Password != before.Password || cfg.Interval != 45 {
		t.Fatal("修改间隔后密码未保留")
	}
	newPassword := "replacement-password-密碼"
	form.Set("password", newPassword)
	if message, err := s.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	if err := s.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(contents, []byte(before.Password)) || bytes.Contains(contents, []byte(newPassword)) {
		t.Fatal("SQLite 文件包含密码明文")
	}
	store, after, err := openConfigStore(ctx, dataDir, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if after != (config{Username: before.Username, Password: newPassword, Carrier: before.Carrier, Interval: 45}) {
		t.Fatal("重新打开数据库后未读取到最新设置")
	}
	missingKeyPath := filepath.Join(keyDir, "missing.key")
	if _, _, err := openConfigStore(ctx, dataDir, missingKeyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("已有数据库缺少密钥时应停止启动", err)
	}
	if _, err := os.Stat(missingKeyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("已有数据库缺少密钥时生成了新密钥", err)
	}
	wrongKeyPath := filepath.Join(keyDir, "wrong.key")
	if err := createKey(wrongKeyPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openConfigStore(ctx, dataDir, wrongKeyPath); err == nil || !strings.Contains(err.Error(), "无法解密") {
		t.Fatal("已有数据库使用错误密钥时应停止启动", err)
	}
}
