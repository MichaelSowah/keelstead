// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// How often a schedule runs, as the page shows it.
const (
	Hourly = "Hourly"
	Daily  = "Daily"
	Weekly = "Weekly"
)

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// Weekdays are the names that a weekly schedule knows.
func Weekdays() []string { return slices.Clone(weekdays) }

// HourlyKept backups always stay with an hourly schedule. After them, one
// stays for each day.
const HourlyKept = 24

// BackupSlots is how many backups the lists can show. No schedule may pass it.
const BackupSlots = 4096

// ScheduleSettings is what a person chooses for scheduled backups. All times
// are UTC. Time is HH:MM and empty for Hourly, which has a Minute. Weekday is
// only set for Weekly. Retention is a number of days, and 0 keeps everything.
type ScheduleSettings struct {
	Frequency string `json:"frequency"`
	Time      string `json:"time"`
	Minute    int    `json:"minute"`
	Weekday   string `json:"weekday"`
	Retention int    `json:"retention"`
	Enabled   bool   `json:"enabled"`
}

// Calendar is when a schedule runs, as one text: "02:00" is daily, "*:05"
// hourly and "Mon 02:00" weekly.
func (s ScheduleSettings) Calendar() string {
	switch s.Frequency {
	case Hourly:
		return fmt.Sprintf("*:%02d", s.Minute)
	case Weekly:
		return s.Weekday[:3] + " " + s.Time
	}
	return s.Time
}

// ReadCalendar is the reverse of Calendar. It knows nothing of the retention.
func ReadCalendar(text string) (s ScheduleSettings, ok bool) {
	day, clock, weekly := strings.Cut(text, " ")
	switch {
	case weekly:
		i := slices.IndexFunc(weekdays, func(name string) bool { return name[:3] == day })
		if i < 0 {
			return s, false
		}
		s.Frequency, s.Weekday, s.Time = Weekly, weekdays[i], clock
	case strings.HasPrefix(text, "*:"):
		minute, err := strconv.Atoi(text[2:])
		s.Frequency, s.Minute = Hourly, minute
		return s, err == nil && len(text) == 4 && dailyTime("00:"+text[2:])
	default:
		s.Frequency, s.Time = Daily, text
	}
	return s, dailyTime(s.Time)
}

// Valid checks the values. What does not belong to the frequency is empty.
func (s ScheduleSettings) Valid() bool {
	switch s.Frequency {
	case Hourly:
		if s.Minute < 0 || s.Minute > 59 || s.Time != "" || s.Weekday != "" {
			return false
		}
	case Daily, Weekly:
		if !dailyTime(s.Time) || s.Minute != 0 || slices.Contains(weekdays, s.Weekday) != (s.Frequency == Weekly) || s.Frequency == Daily && s.Weekday != "" {
			return false
		}
	default:
		return false
	}
	// Two backups always stay, so a weekly one starts at 14 days.
	return s.Retention == 0 || s.Retention == 7 && s.Frequency != Weekly || slices.Contains([]int{14, 30, 90}, s.Retention)
}

// Plain reports a schedule that every version of Keelstead can have.
func (s ScheduleSettings) Plain() bool { return s.Frequency == Daily && s.Retention == 0 }

// Copies is how many backups a schedule keeps. With Manual there is no end.
func (s ScheduleSettings) Copies() int {
	switch {
	case s.Retention == 0:
		return 0
	case s.Frequency == Hourly:
		return HourlyKept + s.Retention - 1
	case s.Frequency == Weekly:
		return max(2, (s.Retention+6)/7)
	}
	return s.Retention
}

// DeletesSooner reports that some backups go earlier than with the settings
// before, or that they go at all. Another frequency can keep fewer copies in
// the same time. Those go as well when backups were missing for a while.
func (s ScheduleSettings) DeletesSooner(before ScheduleSettings) bool {
	return s.Retention != 0 && (before.Retention == 0 || s.Retention < before.Retention || s.Copies() < before.Copies())
}

// ScheduleStats are the facts for the estimate. LastBytes is null before the
// first backup of this site or server. FreeBytes leaves out the reserve, which
// no backup may use. Count is every backup in the list and Scheduled how many
// of them this schedule made.
type ScheduleStats struct {
	LastBytes *int64 `json:"lastBytes"`
	FreeBytes int64  `json:"freeBytes"`
	Count     int    `json:"count"`
	Scheduled int    `json:"scheduled"`
	Capacity  int    `json:"capacity"`
}

// ScheduleEstimate is what a schedule needs. Copies and Bytes are what stays,
// with Manual only up to the next run. Total is how many backups the list then has.
type ScheduleEstimate struct {
	Copies  int    `json:"copies"`
	Bytes   *int64 `json:"bytes"`
	NoSpace bool   `json:"noSpace"`
	Total   int    `json:"total"`
	Over    bool   `json:"over"`
}

// Growth is how many backups come on top of those that are there now. A new
// one is complete before an old one goes, so there is one more for a while.
func (s ScheduleSettings) Growth(scheduled int) int {
	if s.Retention == 0 {
		return 1
	}
	return max(1, s.Copies()+1-scheduled)
}

// Estimate is the same calculation as estimate in web/dashboard/retention.js.
func (s ScheduleSettings) Estimate(now ScheduleStats) (e ScheduleEstimate) {
	extra := s.Growth(now.Scheduled)
	e.Copies = s.Copies()
	if s.Retention == 0 {
		e.Copies = now.Scheduled + 1
	}
	if now.LastBytes != nil {
		bytes := *now.LastBytes * int64(e.Copies)
		e.Bytes = &bytes
		e.NoSpace = *now.LastBytes > 0 && int64(extra) > now.FreeBytes / *now.LastBytes
	}
	e.Total = now.Count + extra
	e.Over = e.Total > now.Capacity
	return e
}

// ScheduleReview is the part of a review about one schedule. Prior is null for
// a new one, and Next for one that goes.
type ScheduleReview struct {
	Prior    *ScheduleSettings `json:"prior"`
	Next     *ScheduleSettings `json:"next"`
	Stats    *ScheduleStats    `json:"stats,omitempty"`
	Estimate *ScheduleEstimate `json:"estimate,omitempty"`
}

// Calendar is when the reviewed schedule runs. It is empty if it goes.
func (s Selection) Calendar() string {
	if s.Schedule != nil {
		return s.Schedule.Calendar()
	}
	return s.Daily
}

// Settings has the whole choice. One without Schedule is daily and keeps
// everything, as before v0.4.7.
func (s Selection) Settings() ScheduleSettings {
	if s.Schedule != nil {
		return *s.Schedule
	}
	return ScheduleSettings{Frequency: Daily, Time: s.Daily, Enabled: true}
}

func parseSchedule(raw []byte) (*ScheduleSettings, bool) {
	var outer struct {
		Schedule json.RawMessage `json:"schedule"`
	}
	if json.Unmarshal(raw, &outer) != nil {
		return nil, false
	}
	var in ScheduleSettings
	f := exactObject(outer.Schedule, &in)
	need := map[string]string{Hourly: "minute", Daily: "time", Weekly: "weekday"}[in.Frequency]
	if f == nil || !f["frequency"] || !f["retention"] || !f["enabled"] || !f[need] {
		return nil, false
	}
	for _, name := range []string{"frequency", "time", "minute", "weekday", "retention", "enabled"} {
		delete(f, name)
	}
	return &in, len(f) == 0 && in.Valid()
}
