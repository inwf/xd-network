package main

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsSaveAndReplacePassword(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dataDir := t.TempDir()
	databasePath := filepath.Join(dataDir, "config.db")
	keyPath := filepath.Join(dataDir, "config.key")
	before := config{Username: "test-account", Password: "original-password-密碼", Carrier: "@dx", Interval: 30}
	s, err := openSettings(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.store.db.Close() })
	if cfg, _, _ := s.current(); cfg != (config{Interval: 60}) {
		t.Fatal("初始设置错误")
	}
	for _, path := range []string{databasePath, keyPath} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("数据库或密钥的权限不是 0600", err, path)
		}
	}

	form := url.Values{
		"username": {before.Username}, "carrier": {before.Carrier},
		"interval": {"30"}, "password": {before.Password},
	}
	if message, err := s.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	form.Set("interval", "45")
	form.Del("password")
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
	store, after, err := openConfigStore(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if after != (config{Username: before.Username, Password: newPassword, Carrier: before.Carrier, Interval: 45}) {
		t.Fatal("重新打开数据库后未读取到最新设置")
	}
	if err := store.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}
	if err := createKey(keyPath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openConfigStore(ctx, dataDir); err == nil || !strings.Contains(err.Error(), "无法解密") {
		t.Fatal("已有数据库使用错误密钥时应停止启动", err)
	}
}

func TestSettingsResetPasswordAfterKeyLoss(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dataDir := t.TempDir()
	keyPath := filepath.Join(dataDir, "config.key")
	form := url.Values{
		"username": {"test-account"},
		"carrier":  {"@dx"},
		"interval": {"45"},
		"password": {"original-password-密碼"},
	}
	initial, err := openSettings(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if message, err := initial.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	if err := initial.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(keyPath); err != nil {
		t.Fatal(err)
	}

	recovery, err := openSettings(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer recovery.store.db.Close()
	cfg, status, _ := recovery.current()
	if cfg != (config{Username: "test-account", Carrier: "@dx", Interval: 45}) || status.Message != "请重新输入校园网密码并保存设置" {
		t.Fatal("恢复页面应保留设置并提示重新输入密码")
	}
	form.Del("password")
	if message, err := recovery.save(ctx, form); message == "" || err != nil {
		t.Fatal("恢复时应要求输入密码", err)
	}
	if _, err := os.Stat(keyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("保存新密码前应保留缺少密钥的状态", err)
	}

	form.Set("password", "new-password-密碼")
	if message, err := recovery.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	if info, err := os.Stat(keyPath); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("保存密码后应创建权限为 0600 的密钥", err)
	}
	reopened, after, err := openConfigStore(ctx, dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	cfg.Password = form.Get("password")
	if after != cfg {
		t.Fatal("重启后应能读取新密码和原设置")
	}
}
