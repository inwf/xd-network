package main

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultInterval        = 60
	invalidIntervalMessage = "检测间隔须为 5 至 86400 秒之间的整数。"
)

var carrierNames = map[string]string{
	"":    "校园网",
	"@dx": "中国电信",
	"@lt": "中国联通",
	"@yd": "中国移动",
}

func validDetectionInterval(interval int) bool {
	return interval >= 5 && interval <= 86400
}

func parseDetectionInterval(value string) (int, error) {
	interval, err := strconv.Atoi(value)
	if err != nil || !validDetectionInterval(interval) {
		return 0, errors.New(invalidIntervalMessage)
	}
	return interval, nil
}

type config struct {
	Username string
	Password string
	Carrier  string
	Interval int
	Schedule detectionSchedule
}

func (c config) validate() string {
	if c.Username == "" || len(c.Username) > 128 {
		return "请输入校园网账号。"
	}
	if c.Password == "" || len(c.Password) > 512 {
		return "请输入有效的校园网密码。"
	}
	if _, ok := carrierNames[c.Carrier]; !ok {
		return "请选择有效的运营商。"
	}
	if !validDetectionInterval(c.Interval) {
		return invalidIntervalMessage
	}
	if !c.Schedule.valid() {
		return "请填写不同的暂停开始和结束时间，或留空两项。"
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

func openSettings(ctx context.Context, dir string) (*settings, error) {
	store, cfg, err := openConfigStore(ctx, dir)
	if err != nil {
		return nil, err
	}
	status := "等待检测"
	if cfg.Username == "" {
		status = "请先保存账号和密码"
	} else if cfg.Password == "" {
		status = "请重新输入校园网密码并保存设置"
	}
	configCtx, cancel := context.WithCancel(ctx)
	return &settings{
		root:   ctx,
		store:  store,
		config: cfg,
		status: checkStatus{Message: status},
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
		return invalidIntervalMessage, nil
	}
	cfg := config{
		Username: strings.TrimSpace(form.Get("username")),
		Password: form.Get("password"),
		Carrier:  form.Get("carrier"),
		Interval: interval,
		Schedule: detectionSchedule{Start: form.Get("pause_start"), End: form.Get("pause_end")},
	}
	if cfg.Password == "" && cfg.Username == s.config.Username && cfg.Carrier == s.config.Carrier {
		cfg.Password = s.config.Password
	}
	if message := cfg.validate(); message != "" {
		return message, nil
	}
	if cfg != s.config {
		if err := s.store.save(ctx, cfg); err != nil {
			return "", err
		}
	} else if form.Get("check_now") != "1" {
		return "", nil
	}
	s.activateConfig(cfg)
	s.status = checkStatus{Message: "等待检测"}
	return "", nil
}

func (s *settings) setInterval(ctx context.Context, interval int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if interval == s.config.Interval {
		return nil
	}
	if err := s.store.setInterval(ctx, interval); err != nil {
		return err
	}
	cfg := s.config
	cfg.Interval = interval
	s.activateConfig(cfg)
	return nil
}

// 调用方持有 mu，取消旧配置的检测并通知检测循环读取新配置。
func (s *settings) activateConfig(cfg config) {
	s.cancel()
	s.config = cfg
	s.ctx, s.cancel = context.WithCancel(s.root)
}
