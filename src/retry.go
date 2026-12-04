package main

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const gatewayLockDuration = 30 * time.Minute

var loginDelays = [...]time.Duration{
	2 * time.Minute,
	4 * time.Minute,
	8 * time.Minute,
	16 * time.Minute,
	32 * time.Minute,
	time.Hour,
}

type loginRetry struct {
	failures    int
	retryAt     int64
	lockedUntil int64
	pending     bool
	preferIP    bool
}

type loginReservation struct {
	loginRetry
	previous loginRetry
}

func (r loginRetry) blockedUntil(now time.Time) time.Time {
	until := max(r.retryAt, r.lockedUntil)
	if until > now.UnixMilli() {
		return time.UnixMilli(until)
	}
	return time.Time{}
}

func readLoginRetry(row *sql.Row) (loginRetry, error) {
	var retry loginRetry
	err := row.Scan(&retry.failures, &retry.retryAt, &retry.lockedUntil, &retry.pending, &retry.preferIP)
	if errors.Is(err, sql.ErrNoRows) {
		return loginRetry{}, nil
	}
	return retry, err
}

const selectLoginRetry = "SELECT failures, retry_at, locked_until, pending, prefer_ip FROM login_retry WHERE username = ?"

func (s *configStore) loginRetry(ctx context.Context, username string) (loginRetry, error) {
	return readLoginRetry(s.db.QueryRowContext(ctx, selectLoginRetry, username))
}

func (s *configStore) reserveLogin(ctx context.Context, username string, now time.Time) (loginReservation, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return loginReservation{}, false, err
	}
	defer tx.Rollback()
	previous, err := readLoginRetry(tx.QueryRowContext(ctx, selectLoginRetry, username))
	retry := loginReservation{loginRetry: previous, previous: previous}
	if err != nil || !retry.blockedUntil(now).IsZero() {
		return retry, false, err
	}

	retry.failures = min(retry.failures+1, len(loginDelays))
	// 给正在进行的请求留出时间，进程异常退出后仍保留本次退避。
	retry.retryAt = now.Add(loginDelays[retry.failures-1] + time.Minute).UnixMilli()
	retry.pending = true
	_, err = tx.ExecContext(ctx, `
		INSERT INTO login_retry (username, failures, retry_at, pending)
		VALUES (?, ?, ?, 1)
		ON CONFLICT(username) DO UPDATE SET failures = excluded.failures, retry_at = excluded.retry_at, pending = 1`,
		username, retry.failures, retry.retryAt)
	if err != nil {
		return loginReservation{}, false, err
	}
	err = tx.Commit()
	return retry, err == nil, err
}

func (s *configStore) finishLogin(ctx context.Context, username string, retry loginReservation, now time.Time, loginErr error, preferIP bool) error {
	deadline := now.Add(loginDelays[retry.failures-1]).UnixMilli()
	failures := retry.failures
	if loginErr == nil {
		deadline, failures = 0, 0
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE login_retry SET failures = ?, retry_at = ?, pending = 0, prefer_ip = ?, locked_until = max(locked_until, ?)
		WHERE username = ? AND pending = 1 AND retry_at = ?`,
		failures, deadline, preferIP && loginErr != nil, gatewayLockUntil(loginErr, now), username, retry.retryAt)
	return err
}

func (s *configStore) releaseLogin(ctx context.Context, username string, retry loginReservation, now time.Time, loginErr error) error {
	previous := retry.previous
	_, err := s.db.ExecContext(ctx, `
		UPDATE login_retry SET failures = ?, retry_at = ?, pending = ?, prefer_ip = ?, locked_until = max(locked_until, ?)
		WHERE username = ? AND pending = 1 AND retry_at = ?`,
		previous.failures, previous.retryAt, previous.pending, previous.preferIP, gatewayLockUntil(loginErr, now),
		username, retry.retryAt)
	return err
}

func (s *configStore) clearLoginRetry(ctx context.Context, username string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE login_retry SET failures = 0, retry_at = 0, pending = 0, prefer_ip = 0
		WHERE username = ? AND failures > 0 AND (pending = 0 OR retry_at <= ?)`, username, now.UnixMilli())
	return err
}

func (s *configStore) recordGatewayLock(ctx context.Context, username string, until int64) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO login_retry (username, locked_until) VALUES (?, ?)
		ON CONFLICT(username) DO UPDATE SET locked_until = max(locked_until, excluded.locked_until)`, username, until)
	return err
}

func gatewayLockUntil(err error, now time.Time) int64 {
	var limited *gatewayRateLimit
	if !errors.As(err, &limited) {
		return 0
	}
	return max(now.Add(gatewayLockDuration).UnixMilli(), limited.until.UnixMilli())
}
