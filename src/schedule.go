package main

import "time"

const clockLayout = "15:04"
const dateTimeLayout = "2006-01-02 15:04"

type detectionSchedule struct {
	Start string
	End   string
}

func (s detectionSchedule) valid() bool {
	if s.Start == "" && s.End == "" {
		return true
	}
	start, startErr := time.Parse(clockLayout, s.Start)
	end, endErr := time.Parse(clockLayout, s.End)
	return startErr == nil && endErr == nil &&
		start.Format(clockLayout) == s.Start && end.Format(clockLayout) == s.End &&
		s.Start != s.End
}

func (s detectionSchedule) window(now time.Time) (start, end time.Time, paused bool) {
	if s.Start == "" {
		return
	}
	now = now.In(beijing)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, beijing)
	startClock, _ := time.Parse(clockLayout, s.Start)
	endClock, _ := time.Parse(clockLayout, s.End)
	start = today.Add(time.Duration(startClock.Hour()*60+startClock.Minute()) * time.Minute)
	end = today.Add(time.Duration(endClock.Hour()*60+endClock.Minute()) * time.Minute)
	if end.Before(start) {
		if now.Before(end) {
			return start.AddDate(0, 0, -1), end, true
		}
		end = end.AddDate(0, 0, 1)
	}
	if now.Before(start) {
		return start, end, false
	}
	if now.Before(end) {
		return start, end, true
	}
	return start.AddDate(0, 0, 1), end.AddDate(0, 0, 1), false
}
