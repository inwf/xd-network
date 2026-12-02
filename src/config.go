package main

import (
	"context"
	"net/url"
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
	store  *configStore
	config config
	status checkStatus
	ctx    context.Context
	cancel context.CancelFunc
}

func openSettings(ctx context.Context, dir, keyPath string) (*settings, error) {
	store, cfg, err := openConfigStore(ctx, dir, keyPath)
	if err != nil {
		return nil, err
	}
	configCtx, cancel := context.WithCancel(ctx)
	return &settings{
		root:   ctx,
		store:  store,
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

func (s *settings) save(ctx context.Context, form url.Values) (string, error) {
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
	if err := s.store.save(ctx, cfg); err != nil {
		return "", err
	}
	s.cancel()
	s.config = cfg
	s.status = checkStatus{Message: "等待检测"}
	s.ctx, s.cancel = context.WithCancel(s.root)
	return "", nil
}
