package main

import "time"

var networkRecheckDelays = [...]time.Duration{
	15 * time.Second,
	30 * time.Second,
	time.Minute,
	2 * time.Minute,
	4 * time.Minute,
	8 * time.Minute,
	10 * time.Minute,
}

func networkRecheckAt(now time.Time, interval time.Duration, failedChecks int, loginUntil time.Time) time.Time {
	delay := networkRecheckDelays[failedChecks-1]
	next := now.Add(min(interval, delay))
	if !loginUntil.IsZero() && loginUntil.Before(next) {
		return now.Add(max(0, loginUntil.Sub(now)))
	}
	return next
}
