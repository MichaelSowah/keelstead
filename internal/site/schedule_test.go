// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package site

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestScheduleNext(t *testing.T) {
	for _, c := range []struct{ line, from, want string }{
		{"* * * * *", "2026-12-27 10:00:00", "2026-12-27 10:01 2026-12-27 10:02 2026-12-27 10:03"},
		// Seconds do not matter, and a run at this very minute is not next.
		{"0 0 * * *", "2026-12-26 23:59:59", "2026-12-27 00:00 2026-12-28 00:00 2026-12-29 00:00"},
		{"0 0 * * *", "2026-12-27 00:00:00", "2026-12-28 00:00 2026-12-29 00:00 2026-12-30 00:00"},
		{"*/20 1,3 * * *", "2026-12-27 01:30:00", "2026-12-27 01:40 2026-12-27 03:00 2026-12-27 03:20"},
		{"10-20/5 0 * * *", "2026-12-27 00:10:00", "2026-12-27 00:15 2026-12-27 00:20 2026-12-28 00:10"},
		{"0 0 29 2 *", "2026-12-27 00:00:00", "2028-02-29 00:00 2032-02-29 00:00 2036-02-29 00:00"},
		{"0 0 31 * *", "2026-01-31 00:00:00", "2026-03-31 00:00 2026-05-31 00:00 2026-07-31 00:00"},
		// Both day fields are set: the 13th, and every Friday.
		{"0 0 13 * fri", "2026-12-10 00:00:00", "2026-12-11 00:00 2026-12-13 00:00 2026-12-18 00:00"},
		// A day field that starts with a star does not count as set.
		{"0 0 */2 * mon", "2026-12-01 00:00:00", "2026-12-07 00:00 2026-12-21 00:00 2027-01-11 00:00"},
		{"0 0 13 * *", "2026-12-10 00:00:00", "2026-12-13 00:00 2027-01-13 00:00 2027-02-13 00:00"},
		{"0 12 * JAN-mar Sun", "2026-12-27 12:00:00", "2027-01-03 12:00 2027-01-10 12:00 2027-01-17 12:00"},
		{"0 12 * * 7", "2026-12-26 12:00:00", "2026-12-27 12:00 2027-01-03 12:00 2027-01-10 12:00"},
		{"0 12 * * 5-7", "2026-12-26 12:00:00", "2026-12-27 12:00 2027-01-01 12:00 2027-01-02 12:00"},
	} {
		s, err := ParseSchedule(c.line)
		if err != nil {
			t.Errorf("%s: %v", c.line, err)
			continue
		}
		var got []string
		for _, v := range s.Next(at(t, c.from), 3) {
			if !s.Matches(v) || s.Matches(v.Add(-time.Minute)) && c.line != "* * * * *" {
				t.Errorf("%s: %s does not match alone", c.line, v)
			}
			got = append(got, v.Format("2006-01-02 15:04"))
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s from %s: %s, want %s", c.line, c.from, strings.Join(got, " "), c.want)
		}
	}
}

func TestScheduleUsesUTC(t *testing.T) {
	s, err := ParseSchedule("30 6 * * *")
	if err != nil {
		t.Fatal(err)
	}
	zone := time.FixedZone("east", 5*3600+1800)
	if !s.Matches(time.Date(2026, 12, 27, 12, 0, 0, 0, zone)) || s.Matches(time.Date(2026, 12, 27, 6, 30, 0, 0, zone)) {
		t.Fatal("not in UTC")
	}
	if got := s.Next(time.Date(2026, 12, 27, 12, 0, 0, 0, zone), 1)[0]; got.Location() != time.UTC || got.Day() != 28 {
		t.Fatal(got)
	}
}

func TestScheduleRefusals(t *testing.T) {
	for line, field := range map[string]string{
		"60 * * * *": "minute", "* 24 * * *": "hour", "* * 0 * *": "day of month", "* * 32 * *": "day of month",
		"* * * 13 *": "month", "* * * 0 *": "month", "* * * * 8": "day of week", "* * * * mon-sun": "day of week",
		"*/0 * * * *": "minute", "5/15 * * * *": "minute", "1-5-7 * * * *": "minute", "1, * * * *": "minute",
		"*/2/2 * * * *": "minute", "mon * * * *": "minute", "20-10 * * * *": "minute", "+5 * * * *": "minute",
		"-5 * * * *": "minute", "*-5 * * * *": "minute", "99999999999999999999 * * * *": "minute", "*/99999999999999999999 * * * *": "minute",
		// A step past the end of its range would run once, which nobody means.
		"*/61 * * * *": "minute", "0-59/90 * * * *": "minute", "10-20/12 * * * *": "minute", "* */25 * * *": "hour",
		"* * */32 * *": "day of month", "* * * */13 *": "month", "* * * * */8": "day of week", "* * * * 0-7/8": "day of week", "* * * * mon-fri/6": "day of week",
	} {
		var wrong *ScheduleError
		if _, err := ParseSchedule(line); !errors.As(err, &wrong) || wrong.Field != field {
			t.Errorf("%s: %v", line, err)
		}
	}
	for _, line := range []string{"", "@reboot", "@daily", "* * * *", "* * * * * *", "* * * *\n*", "0 0 30 2 *", "0 0 31 4,6,9,11 *", "* * * * *" + strings.Repeat(",*", 130)} {
		var wrong *ScheduleError
		if _, err := ParseSchedule(line); !errors.As(err, &wrong) || wrong.Field != "" {
			t.Errorf("%q: %v", line, err)
		}
	}
}

// The largest step still says something true: every 60 minutes, every 24 hours.
func TestLargestStep(t *testing.T) {
	for _, line := range []string{"*/60 * * * *", "10-20/11 * * * *", "0 */24 * * *", "0 0 */31 * *", "0 0 1 */12 *", "0 0 * * */7", "0 0 * * mon-fri/5"} {
		if _, err := ParseSchedule(line); err != nil {
			t.Error(line, err)
		}
	}
}

func TestScheduleText(t *testing.T) {
	s, err := ParseSchedule("  0  0\t* *   MON ")
	if err != nil || s.String() != "0 0 * * mon" || s.Template() != "Custom" {
		t.Fatal(s, err)
	}
	for _, c := range Templates {
		s, err := ParseSchedule(c.Schedule)
		if err != nil || s.Template() != c.Name || s.String() != c.Schedule {
			t.Error(c, err)
		}
	}
	// A step of one means every value, but the line is still a star.
	a, _ := ParseSchedule("*/1 * * * *")
	if a.Template() != "Custom" || !a.Matches(at(t, "2026-12-27 10:01:00")) {
		t.Fatal("a step of one")
	}
}
