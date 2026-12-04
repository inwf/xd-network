package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestLoginRetryPersistsThroughSettingsChangesAndRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	options, err := openSettings(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer options.store.db.Close()
	form := url.Values{"username": {"test-account"}, "password": {"test-password"}, "interval": {"60"}}
	if message, err := options.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	wantDelays := []time.Duration{2, 4, 8, 16, 32, 60, 60}
	username := form.Get("username")
	for _, minutes := range wantDelays {
		retry, ok, err := options.store.reserveLogin(ctx, username, now)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if err := options.store.finishLogin(ctx, username, retry, now, errors.New("认证失败"), false); err != nil {
			t.Fatal(err)
		}
		until := now.Add(minutes * time.Minute)
		blocked, ok, err := options.store.reserveLogin(ctx, username, until.Add(-time.Millisecond))
		if err != nil || ok || !blocked.blockedUntil(now).Equal(until) {
			t.Fatal(blocked, ok, err)
		}
		now = until
	}
	retry, ok, err := options.store.reserveLogin(ctx, username, now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	limit := &gatewayRateLimit{until: now.Add(90 * time.Minute)}
	if err := options.store.finishLogin(ctx, username, retry, now, limit, false); err != nil {
		t.Fatal(err)
	}
	form.Set("interval", "30")
	form.Del("password")
	form.Set("pause_start", "23:00")
	form.Set("pause_end", "06:00")
	if message, err := options.save(ctx, form); message != "" || err != nil {
		t.Fatal(message, err)
	}
	if err := options.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, cfg, err := openConfigStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	if cfg.Schedule != (detectionSchedule{"23:00", "06:00"}) || cfg.Interval != 30 {
		t.Fatal(cfg)
	}
	if err := reopened.clearLoginRetry(ctx, username, now); err != nil {
		t.Fatal(err)
	}
	locked, ok, err := reopened.reserveLogin(ctx, username, now)
	if err != nil || ok || locked.failures != 0 || !locked.blockedUntil(now).Equal(limit.until) {
		t.Fatal(locked, ok, err)
	}
}

func TestUnfinishedLoginReservationSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	first, _, err := openConfigStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.db.Close()
	second, _, err := openConfigStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	attempt, ok, err := second.reserveLogin(ctx, "test-account", now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := second.db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := first.clearLoginRetry(ctx, "test-account", now); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := first.reserveLogin(ctx, "test-account", now); err != nil || ok {
		t.Fatal(ok, err)
	}
	if _, ok, err := first.reserveLogin(ctx, "test-account", time.UnixMilli(attempt.retryAt)); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestGatewayLockDeadline(t *testing.T) {
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	for _, example := range []struct {
		value string
		wait  time.Duration
	}{
		{"", 30 * time.Minute},
		{"10", 30 * time.Minute},
		{"3600", time.Hour},
		{now.Add(2 * time.Hour).Format(http.TimeFormat), 2 * time.Hour},
	} {
		err := &gatewayRateLimit{until: retryAfterTime(example.value, now)}
		if got := gatewayLockUntil(err, now); got != now.Add(example.wait).UnixMilli() {
			t.Fatal(example, got)
		}
	}
}

func TestLoginRouteAndBackoffSurviveCancellationBeforeSubmission(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, _, err := openConfigStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	const username = "test-account"
	now := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	initial, ok, err := store.reserveLogin(ctx, username, now)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if err := store.finishLogin(ctx, username, initial, now, errPortalUnavailable, true); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	reopened, _, err := openConfigStore(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	reservation, ok, err := reopened.reserveLogin(ctx, username, now)
	if err != nil || !ok || !reservation.preferIP || reservation.failures != 2 {
		t.Fatal(reservation, ok, err)
	}

	checkCtx, cancel := context.WithCancel(ctx)
	cancel()
	portal := newPortalClient("https://"+portalIP, portalHost)
	submitted, loginErr := portal.login(checkCtx, nil)
	if submitted || !errors.Is(loginErr, context.Canceled) {
		t.Fatal(submitted, loginErr)
	}
	if err := reopened.releaseLogin(context.WithoutCancel(checkCtx), username, reservation, now, loginErr); err != nil {
		t.Fatal(err)
	}
	retry, err := store.loginRetry(ctx, username)
	if err != nil || retry.pending || !retry.preferIP || retry.failures != 1 || !retry.blockedUntil(now).IsZero() {
		t.Fatal(retry, err)
	}
	next, ok, err := store.reserveLogin(ctx, username, now)
	if err != nil || !ok || !next.preferIP || next.failures != 2 {
		t.Fatal(next, ok, err)
	}
	if err := store.finishLogin(ctx, username, next, now, nil, false); err != nil {
		t.Fatal(err)
	}
	retry, err = reopened.loginRetry(ctx, username)
	if err != nil || retry != (loginRetry{}) {
		t.Fatal(retry, err)
	}
}
