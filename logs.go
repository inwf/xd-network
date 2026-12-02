package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var beijing = time.FixedZone("CST", 8*60*60)

const logDate = "2006-01-02"
const logPrefix = "xd-network-"

type dailyLogs string

func (logs dailyLogs) append(message string) error {
	now := time.Now().In(beijing)
	path := filepath.Join(string(logs), logPrefix+now.Format(logDate)+".log")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0644)
	if err != nil {
		return err
	}
	_, writeErr := fmt.Fprintf(file, "%s %s\n", now.Format(time.RFC3339), message)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

func (logs dailyLogs) prune(now time.Time) error {
	cutoff := now.In(beijing).AddDate(0, 0, -6).Format(logDate)
	entries, err := os.ReadDir(string(logs))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, logPrefix) || !strings.HasSuffix(name, ".log") {
			continue
		}
		date := strings.TrimSuffix(strings.TrimPrefix(name, logPrefix), ".log")
		if _, err := time.Parse(logDate, date); err != nil || date >= cutoff {
			continue
		}
		if err := os.Remove(filepath.Join(string(logs), name)); err != nil {
			return err
		}
	}
	return nil
}

func untilMidnight() time.Duration {
	now := time.Now().In(beijing)
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, beijing)
	return midnight.Sub(now)
}
