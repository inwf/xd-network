package main

import (
	"testing"
	"time"
)

func TestDetectionScheduleWindow(t *testing.T) {
	for _, example := range []struct {
		schedule detectionSchedule
		now      string
		start    string
		end      string
		paused   bool
	}{
		{detectionSchedule{"00:00", "06:00"}, "2026-12-04 00:00", "2026-12-04 00:00", "2026-12-04 06:00", true},
		{detectionSchedule{"00:00", "06:00"}, "2026-12-04 06:00", "2026-12-05 00:00", "2026-12-05 06:00", false},
		{detectionSchedule{"23:00", "06:00"}, "2026-12-04 22:59", "2026-12-04 23:00", "2026-12-05 06:00", false},
		{detectionSchedule{"23:00", "06:00"}, "2026-12-04 23:00", "2026-12-04 23:00", "2026-12-05 06:00", true},
		{detectionSchedule{"23:00", "06:00"}, "2026-12-05 00:00", "2026-12-04 23:00", "2026-12-05 06:00", true},
		{detectionSchedule{"23:00", "06:00"}, "2026-12-05 06:00", "2026-12-05 23:00", "2026-12-06 06:00", false},
	} {
		now, err := time.ParseInLocation(dateTimeLayout, example.now, beijing)
		if err != nil {
			t.Fatal(err)
		}
		start, end, paused := example.schedule.window(now.UTC())
		if start.Format(dateTimeLayout) != example.start || end.Format(dateTimeLayout) != example.end || paused != example.paused {
			t.Fatal(example, start, end, paused)
		}
	}
	for _, schedule := range []detectionSchedule{{"", "06:00"}, {"23:00", "23:00"}, {"6:00", "07:00"}, {"23:00", "24:00"}} {
		if schedule.valid() {
			t.Fatal(schedule)
		}
	}
	var disabled detectionSchedule
	if start, end, paused := disabled.window(time.Now()); !disabled.valid() || !start.IsZero() || !end.IsZero() || paused {
		t.Fatal(start, end, paused)
	}
}
