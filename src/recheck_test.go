package main

import (
	"testing"
	"time"
)

func TestNetworkRecheckAt(t *testing.T) {
	now := time.Date(2026, 12, 5, 20, 57, 28, 0, beijing)
	interval := 4000 * time.Second
	for index, seconds := range []int{15, 30, 60, 120, 240, 480, 600} {
		want := now.Add(time.Duration(seconds) * time.Second)
		if got := networkRecheckAt(now, interval, index+1, time.Time{}); !got.Equal(want) {
			t.Errorf("第 %d 级的复查时间为 %s，预期为 %s", index+1, got, want)
		}
	}

	for _, tc := range []struct {
		name       string
		interval   time.Duration
		loginUntil time.Time
		wait       time.Duration
	}{
		{"配置的间隔更短", 5 * time.Second, time.Time{}, 5 * time.Second},
		{"恢复登录早于计划复查", interval, now.Add(12 * time.Second), 12 * time.Second},
		{"恢复登录晚于计划复查", interval, now.Add(20 * time.Minute), 10 * time.Minute},
		{"安排计时期间恢复登录", interval, now.Add(-time.Millisecond), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := networkRecheckAt(now, tc.interval, 7, tc.loginUntil)
			if wait := got.Sub(now); wait != tc.wait {
				t.Errorf("等待时间为 %s，预期为 %s", wait, tc.wait)
			}
		})
	}
}
