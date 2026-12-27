// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxSchedule is the longest schedule in bytes.
const MaxSchedule = 256

// Templates are the schedules with a name, as the screen shows them.
var Templates = []struct{ Name, Schedule string }{
	{"Every minute", "* * * * *"},
	{"Every 5 minutes", "*/5 * * * *"},
	{"Every 15 minutes", "*/15 * * * *"},
	{"Hourly", "0 * * * *"},
	{"Every 6 hours", "0 */6 * * *"},
	{"Daily", "0 0 * * *"},
	{"Weekly", "0 0 * * 1"},
	{"Monthly", "0 0 1 * *"},
}

// ScheduleError names the field that is wrong, or none for the whole line.
type ScheduleError struct{ Field string }

func (e *ScheduleError) Error() string {
	if e.Field == "" {
		return "enter five schedule fields, minute hour day month weekday, that match at least one date"
	}
	return "check the " + e.Field + " field of the schedule"
}

type scheduleField struct {
	name     string
	min, max int
	words    []string
}

var scheduleFields = [5]scheduleField{
	{"minute", 0, 59, nil},
	{"hour", 0, 23, nil},
	{"day of month", 1, 31, nil},
	{"month", 1, 12, []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}},
	{"day of week", 0, 7, []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}},
}

// Schedule holds the five fields of cron in UTC, as sets of bits.
type Schedule struct {
	line   string
	fields [5]uint64
	// either is set when both day fields limit the days. Then a day needs
	// only one of them, as in every cron.
	either bool
}

// horizon is how far Next looks. A leap day is at most 8 years away.
const horizon = 16 * 366

// ParseSchedule reads five fields with lists, ranges, steps and names. A step
// needs a star or a range: programs disagree about what 5/15 means. It cannot be
// larger than its range, because the line would then run less than it says.
func ParseSchedule(line string) (Schedule, error) {
	var s Schedule
	parts := strings.Fields(strings.ToLower(line))
	if len(line) > MaxSchedule || len(parts) != 5 || strings.ContainsAny(line, "\r\n") {
		return s, &ScheduleError{}
	}
	for i, part := range parts {
		for item := range strings.SplitSeq(part, ",") {
			set, ok := scheduleFields[i].parse(item)
			if !ok {
				return Schedule{}, &ScheduleError{scheduleFields[i].name}
			}
			s.fields[i] |= set
		}
	}
	if s.fields[4]&(1<<7) != 0 {
		s.fields[4] |= 1 // Sunday is 0 and 7.
	}
	s.line = strings.Join(parts, " ")
	s.either = parts[2][0] != '*' && parts[4][0] != '*'
	if s.Next(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC), 1) == nil {
		return Schedule{}, &ScheduleError{}
	}
	return s, nil
}

func (f scheduleField) parse(item string) (set uint64, ok bool) {
	item, by, stepped := strings.Cut(item, "/")
	step := 1
	if stepped {
		if step, ok = digits(by); !ok || step < 1 {
			return 0, false
		}
	}
	first, last := f.min, f.max
	if item != "*" {
		from, to, ranged := strings.Cut(item, "-")
		if first, ok = f.number(from); !ok || stepped && !ranged {
			return 0, false
		}
		if last = first; ranged {
			if last, ok = f.number(to); !ok || last < first {
				return 0, false
			}
		}
	}
	width := last - first + 1
	if f.max == 7 {
		width = min(width, 7) // Sunday is 0 and 7.
	}
	if step > width {
		return 0, false
	}
	for n := first; n <= last; n += step {
		set |= 1 << n
	}
	return set, true
}

func (f scheduleField) number(text string) (int, bool) {
	if i := slices.Index(f.words, text); i >= 0 {
		return f.min + i, true
	}
	n, ok := digits(text)
	return n, ok && n >= f.min && n <= f.max
}

func digits(text string) (int, bool) {
	if text == "" || len(text) > 4 || strings.Trim(text, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.Atoi(text)
	return n, err == nil
}

func (s Schedule) has(field, n int) bool { return s.fields[field]&(1<<n) != 0 }

func (s Schedule) day(t time.Time) bool {
	if !s.has(3, int(t.Month())) {
		return false
	}
	month, week := s.has(2, t.Day()), s.has(4, int(t.Weekday()))
	return month && week || s.either && (month || week)
}

// Matches reports whether a run starts in the minute of t.
func (s Schedule) Matches(t time.Time) bool {
	t = t.UTC()
	return s.has(0, t.Minute()) && s.has(1, t.Hour()) && s.day(t)
}

// Next returns up to n minutes after the one of t. It looks at days first, so
// a rare date costs little.
func (s Schedule) Next(t time.Time, n int) (out []time.Time) {
	t = t.UTC().Truncate(time.Minute)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for range horizon {
		if s.day(day) {
			for h := range 24 {
				for m := range 60 {
					at := day.Add(time.Duration(h*60+m) * time.Minute)
					if s.has(1, h) && s.has(0, m) && at.After(t) {
						if out = append(out, at); len(out) == n {
							return out
						}
					}
				}
			}
		}
		day = day.AddDate(0, 0, 1)
	}
	return out
}

func (s Schedule) String() string { return s.line }

// Template is the name of a schedule that has one, or Custom.
func (s Schedule) Template() string {
	for _, t := range Templates {
		if t.Schedule == s.line {
			return t.Name
		}
	}
	return "Custom"
}
