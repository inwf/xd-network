package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type config struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Carrier  string `json:"carrier"`
	Interval int    `json:"interval_seconds"`
}

func (c config) validate() string {
	if c.Username == "" || len(c.Username) > 128 {
		return "请输入校园网账号。"
	}
	if c.Password == "" || len(c.Password) > 512 {
		return "请输入有效的校园网密码。"
	}
	switch c.Carrier {
	case "", "@dx", "@lt", "@yd":
	default:
		return "请选择有效的运营商。"
	}
	if c.Interval < 5 || c.Interval > 86400 {
		return "检测间隔须为 5 至 86400 秒之间的整数。"
	}
	return ""
}

type checkStatus struct {
	Message string
	At      time.Time
}

type settings struct {
	mu     sync.RWMutex
	root   context.Context
	file   string
	config config
	status checkStatus
	ctx    context.Context
	cancel context.CancelFunc
}

func openSettings(ctx context.Context, dir string) (*settings, error) {
	file := filepath.Join(dir, "config.json")
	cfg := config{Interval: 60}
	data, err := os.ReadFile(file)
	if err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, errors.New("无法解析 config.json")
		}
		if message := cfg.validate(); message != "" {
			return nil, errors.New(message)
		}
		if err := os.Chmod(file, 0600); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	configCtx, cancel := context.WithCancel(ctx)
	return &settings{
		root:   ctx,
		file:   file,
		config: cfg,
		status: checkStatus{Message: "等待检测"},
		ctx:    configCtx,
		cancel: cancel,
	}, nil
}

func (s *settings) current() (config, checkStatus, context.Context) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.config, s.status, s.ctx
}

func (s *settings) record(ctx context.Context, message string) (applied, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx != ctx || ctx.Err() != nil {
		return false, false
	}
	changed = s.status.Message != message
	s.status = checkStatus{Message: message, At: time.Now()}
	return true, changed
}

func (s *settings) save(form url.Values) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	interval, err := strconv.Atoi(form.Get("interval"))
	if err != nil {
		return "检测间隔须为 5 至 86400 秒之间的整数。", nil
	}
	cfg := config{
		Username: strings.TrimSpace(form.Get("username")),
		Password: form.Get("password"),
		Carrier:  form.Get("carrier"),
		Interval: interval,
	}
	if cfg.Password == "" && cfg.Username == s.config.Username && cfg.Carrier == s.config.Carrier {
		cfg.Password = s.config.Password
	}
	if message := cfg.validate(); message != "" {
		return message, nil
	}
	if cfg == s.config {
		return "", nil
	}
	if err := writeConfig(s.file, cfg); err != nil {
		return "", err
	}
	s.cancel()
	s.config = cfg
	s.status = checkStatus{Message: "等待检测"}
	s.ctx, s.cancel = context.WithCancel(s.root)
	return "", nil
}

func writeConfig(path string, cfg config) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := json.NewEncoder(file).Encode(cfg); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
