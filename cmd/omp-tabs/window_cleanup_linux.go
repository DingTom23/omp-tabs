//go:build linux

package main

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const clockTicksPerSecond = 100

func unixProcessStart(pid int) (time.Time, bool) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return time.Time{}, false
	}
	return parseProcStatStart(string(data), clockTicksPerSecond)
}

// parseProcStatStart parses field 22 (starttime) from /proc/<pid>/stat. The
// comm field may contain spaces and parentheses, so parsing resumes after the
// last ')'.
func parseProcStatStart(raw string, ticks int64) (time.Time, bool) {
	idx := strings.LastIndexByte(raw, ')')
	if idx < 0 || idx+2 >= len(raw) {
		return time.Time{}, false
	}
	fields := strings.Fields(raw[idx+2:])
	if len(fields) <= 19 {
		return time.Time{}, false
	}
	startTicks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil || startTicks <= 0 || ticks <= 0 {
		return time.Time{}, false
	}
	boot, ok := systemBootTime()
	if !ok {
		return time.Time{}, false
	}
	sec := startTicks / ticks
	rem := startTicks % ticks
	return boot.Add(time.Duration(sec)*time.Second + time.Duration(rem)*time.Second/time.Duration(ticks)), true
}

func systemBootTime() (time.Time, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "btime ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return time.Time{}, false
		}
		sec, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || sec <= 0 {
			return time.Time{}, false
		}
		return time.Unix(sec, 0), true
	}
	return time.Time{}, false
}
