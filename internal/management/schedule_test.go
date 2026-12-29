// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"testing"
)

func TestCalendar(t *testing.T) {
	for text, want := range map[string]ScheduleSettings{
		"02:00":     {Frequency: Daily, Time: "02:00"},
		"*:05":      {Frequency: Hourly, Minute: 5},
		"*:00":      {Frequency: Hourly},
		"Sun 23:59": {Frequency: Weekly, Weekday: "Sunday", Time: "23:59"},
	} {
		got, ok := ReadCalendar(text)
		if !ok || got != want || got.Calendar() != text || !got.Valid() {
			t.Error(text, got, ok)
		}
	}
	for _, text := range []string{"", "2:00", "24:00", "*:60", "*:5", "*:-1", "*:+1", "*:005", "Mon", "Mon ", "Mon 2:00", "mon 02:00", "Monday 02:00", " 02:00", "Mon *:05", "02:00 "} {
		if got, ok := ReadCalendar(text); ok {
			t.Error("accepted", text, got)
		}
	}
}

func TestScheduleInput(t *testing.T) {
	for body, calendar := range map[string]string{
		`{"schedule":{"frequency":"Hourly","minute":0,"retention":7,"enabled":true},"mode":"local"}`:                               "*:00",
		`{"schedule":{"frequency":"Daily","time":"02:00","minute":0,"weekday":"","retention":0,"enabled":false},"mode":"offsite"}`: "02:00",
		`{"schedule":{"frequency":"Weekly","time":"02:00","weekday":"Friday","retention":90,"enabled":true},"mode":"local"}`:       "Fri 02:00",
		`{"daily":"02:00","mode":"local"}`: "02:00",
	} {
		in, ok := ParseDeployment("host-schedule_preview", []byte(body))
		if !ok || in.Calendar() != calendar {
			t.Error(body, in, ok)
			continue
		}
		// The agent reads the sealed selection once more before it runs.
		again, _ := json.Marshal(in.Selection)
		if back, ok := ParseDeployment("host-schedule_preview", again); !ok || back.Settings() != in.Settings() {
			t.Error("sealed", string(again))
		}
	}
	for name, body := range map[string]string{
		"no frequency":     `{"schedule":{"time":"02:00","retention":0,"enabled":true},"mode":"local"}`,
		"no retention":     `{"schedule":{"frequency":"Daily","time":"02:00","enabled":true},"mode":"local"}`,
		"no state":         `{"schedule":{"frequency":"Daily","time":"02:00","retention":0},"mode":"local"}`,
		"no minute":        `{"schedule":{"frequency":"Hourly","retention":0,"enabled":true},"mode":"local"}`,
		"no day":           `{"schedule":{"frequency":"Weekly","time":"02:00","retention":0,"enabled":true},"mode":"local"}`,
		"no time":          `{"schedule":{"frequency":"Weekly","weekday":"Friday","retention":0,"enabled":true},"mode":"local"}`,
		"other day":        `{"schedule":{"frequency":"Weekly","time":"02:00","weekday":"Fri","retention":0,"enabled":true},"mode":"local"}`,
		"other period":     `{"schedule":{"frequency":"Daily","time":"02:00","retention":1,"enabled":true},"mode":"local"}`,
		"negative period":  `{"schedule":{"frequency":"Daily","time":"02:00","retention":-7,"enabled":true},"mode":"local"}`,
		"weekly for seven": `{"schedule":{"frequency":"Weekly","time":"02:00","weekday":"Friday","retention":7,"enabled":true},"mode":"local"}`,
		"minute 60":        `{"schedule":{"frequency":"Hourly","minute":60,"retention":0,"enabled":true},"mode":"local"}`,
		"hourly with time": `{"schedule":{"frequency":"Hourly","minute":5,"time":"02:00","retention":0,"enabled":true},"mode":"local"}`,
		"monthly":          `{"schedule":{"frequency":"Monthly","time":"02:00","retention":0,"enabled":true},"mode":"local"}`,
		"unknown field":    `{"schedule":{"frequency":"Daily","time":"02:00","retention":0,"enabled":true,"id":"x"},"mode":"local"}`,
		"null":             `{"schedule":null,"mode":"local"}`,
		"both shapes":      `{"daily":"02:00","schedule":{"frequency":"Daily","time":"02:00","retention":0,"enabled":true},"mode":"local"}`,
		"no mode":          `{"schedule":{"frequency":"Daily","time":"02:00","retention":0,"enabled":true}}`,
	} {
		if _, ok := ParseDeployment("site-schedule_preview", []byte(body)); ok {
			t.Error("accepted", name)
		}
	}
}

// The numbers come from web/dashboard/retention.js.
func TestScheduleEstimate(t *testing.T) {
	size := int64(1000)
	for name, x := range map[string]struct {
		frequency              string
		days                   int
		stats                  ScheduleStats
		copies, total          int
		bytes                  int64
		noSpace, over, unknown bool
	}{
		"manual":           {Daily, 0, ScheduleStats{&size, 1000, 9, 4, 4096}, 5, 10, 5000, false, false, false},
		"hourly":           {Hourly, 7, ScheduleStats{&size, 31000, 0, 0, 4096}, 30, 31, 30000, false, false, false},
		"hourly no room":   {Hourly, 7, ScheduleStats{&size, 30999, 0, 0, 4096}, 30, 31, 30000, true, false, false},
		"weekly":           {Weekly, 14, ScheduleStats{&size, 90000, 3, 0, 4096}, 2, 6, 2000, false, false, false},
		"weekly 30":        {Weekly, 30, ScheduleStats{&size, 90000, 3, 0, 4096}, 5, 9, 5000, false, false, false},
		"daily, half full": {Daily, 30, ScheduleStats{&size, 16000, 20, 15, 4096}, 30, 36, 30000, false, false, false},
		"already full":     {Daily, 7, ScheduleStats{&size, 1000, 40, 30, 4096}, 7, 41, 7000, false, false, false},
		"list full":        {Daily, 7, ScheduleStats{&size, 90000, 4089, 0, 4096}, 7, 4097, 7000, false, true, false},
		"list just fits":   {Daily, 7, ScheduleStats{&size, 90000, 4088, 0, 4096}, 7, 4096, 7000, false, false, false},
		"no backup yet":    {Daily, 7, ScheduleStats{nil, 0, 0, 0, 4096}, 7, 8, 0, false, false, true},
	} {
		got := ScheduleSettings{Frequency: x.frequency, Retention: x.days}.Estimate(x.stats)
		if got.Copies != x.copies || got.Total != x.total || got.NoSpace != x.noSpace || got.Over != x.over || (got.Bytes == nil) != x.unknown || got.Bytes != nil && *got.Bytes != x.bytes {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestDeletesSooner(t *testing.T) {
	set := func(frequency string, days int) ScheduleSettings {
		return ScheduleSettings{Frequency: frequency, Retention: days}
	}
	for _, c := range []struct {
		before, next ScheduleSettings
		want         bool
	}{
		{set(Daily, 30), set(Daily, 30), false},
		{set(Daily, 30), set(Daily, 90), false},
		{set(Daily, 30), set(Daily, 14), true},
		{set(Daily, 0), set(Daily, 90), true},
		{set(Daily, 30), set(Daily, 0), false},
		{set(Daily, 30), set(Hourly, 30), false},
		// The same or a longer time, but with fewer copies.
		{set(Daily, 30), set(Weekly, 30), true},
		{set(Daily, 7), set(Weekly, 14), true},
		{set(Hourly, 7), set(Daily, 14), true},
	} {
		if got := c.next.DeletesSooner(c.before); got != c.want {
			t.Errorf("%+v to %+v: %t", c.before, c.next, got)
		}
	}
}
