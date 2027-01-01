package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// statusEffortSetting is stored under appearance.statusEffort in omp-tabs.yml.
// An empty value or a bare side places the segment at the end of that side.
// OMP's own statusLine schema rejects unknown segment ids, so effort is drawn
// by the omp-tabs extension instead of config.yml.
const statusEffortKey = "statusEffort"

func canonicalStatusEffort(raw string) (string, bool) {
	v := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
	if v == "" {
		return "", true
	}
	switch v {
	case "off", "left", "right":
		return v, true
	}
	fields := strings.Fields(v)
	if len(fields) != 2 || (fields[0] != "left" && fields[0] != "right") {
		return "", false
	}
	n, err := strconv.Atoi(fields[1])
	if err != nil || n < 0 || n > 99 {
		return "", false
	}
	return fields[0] + " " + strconv.Itoa(n), true
}

func effortSideIndex(raw string) (side string, index int) {
	v, ok := canonicalStatusEffort(raw)
	if !ok {
		v = ""
	}
	switch {
	case v == "":
		return "left", -1
	case v == "off":
		return "off", -1
	}
	fields := strings.Fields(v)
	if len(fields) == 1 {
		return fields[0], -1
	}
	n, _ := strconv.Atoi(fields[1])
	return fields[0], n
}

// resolveStatusEffort clamps the insertion slot to 0..count for the chosen
// side. A negative index means "at the end".
func resolveStatusEffort(raw string, leftCount, rightCount int) (side string, index int) {
	side, index = effortSideIndex(raw)
	if side == "off" {
		return "off", -1
	}
	count := leftCount
	if side == "right" {
		count = rightCount
	}
	if index < 0 || index > count {
		index = count
	}
	return side, index
}

func insertStatusSegment(list []string, index int, id string) []string {
	if index < 0 || index > len(list) {
		index = len(list)
	}
	out := make([]string, 0, len(list)+1)
	out = append(out, list[:index]...)
	out = append(out, id)
	out = append(out, list[index:]...)
	return out
}

// previewStatusSegments mirrors where OMP will paint the extension-owned
// effort segment: left goes to the bottom bar in Claude shape, right to the
// top-rule chip. It is never written into OMP's leftSegments/rightSegments.
func previewStatusSegments(sl ompStatusLineConfig, effort string) (left, right []string) {
	left, right = effectiveSegments(sl)
	left = slices.DeleteFunc(slices.Clone(left), func(s string) bool { return s == "effort" })
	right = slices.DeleteFunc(slices.Clone(right), func(s string) bool { return s == "effort" })
	side, index := resolveStatusEffort(effort, len(left), len(right))
	switch side {
	case "left":
		left = insertStatusSegment(left, index, "effort")
	case "right":
		right = insertStatusSegment(right, index, "effort")
	}
	return left, right
}

func (a *app) statusSegmentSlot(id string) (string, int) {
	left, right := effectiveSegments(a.ompCfg.StatusLine)
	eside, eidx := resolveStatusEffort(a.settings.appearance.StatusEffort, len(left), len(right))
	if id == "effort" {
		if eside == "off" {
			return "off", 0
		}
		return eside, eidx + 1
	}
	side, pos := segmentSlot(a.ompCfg.StatusLine, id)
	if side != "off" && eside == side && eidx <= pos-1 {
		pos++
	}
	return side, pos
}

func (a *app) setEffortSide(side string) error {
	side = strings.ToLower(strings.TrimSpace(side))
	if side == "" {
		side = "off"
	}
	value := side
	switch side {
	case "off":
	case "left", "right":
		curSide, curIdx := effortSideIndex(a.settings.appearance.StatusEffort)
		if curSide == side && curIdx >= 0 {
			value = fmt.Sprintf("%s %d", side, curIdx)
		}
	default:
		return fmt.Errorf(local("未知 Effort 位置：%s", "unknown effort position: %s"), side)
	}
	return saveSetting(a.settingsFile, "appearance", statusEffortKey, value)
}

func (a *app) moveEffort(delta int) (bool, error) {
	left, right := effectiveSegments(a.ompCfg.StatusLine)
	side, index := resolveStatusEffort(a.settings.appearance.StatusEffort, len(left), len(right))
	if side == "off" {
		return false, nil
	}
	count := len(left)
	if side == "right" {
		count = len(right)
	}
	next := min(count, max(0, index+delta))
	if next == index {
		return false, nil
	}
	return true, saveSetting(a.settingsFile, "appearance", statusEffortKey, fmt.Sprintf("%s %d", side, next))
}
