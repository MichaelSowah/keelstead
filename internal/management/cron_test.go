// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package management

import (
	"encoding/json"
	"strings"
	"testing"
)

func cronForm(command string) string {
	return `{"cron":{"name":"Reports","schedule":"0 6 * * *","command":{"text":"` + command + `","limit":60},"on":true}}`
}

func TestParseCron(t *testing.T) {
	const id = "17d50b48-8983-429e-baeb-7ec122d43c75"
	good := cronForm("php glueful reports:send")
	for _, body := range []string{good, strings.Replace(good, `"name"`, `"id":"`+id+`","name"`, 1), strings.Replace(good, "true", "false", 1),
		// The review names the field that is wrong, so the form passes here.
		cronForm("php 'open"), strings.Replace(good, "0 6", "99 6", 1)} {
		in, ok := ParseDeployment(SaveCron+"_preview", []byte(body))
		if !ok {
			t.Fatal(body)
		}
		again, ok := ParseDeployment(SaveCron+"_preview", in.Selection.Body())
		a, _ := json.Marshal(in.Cron)
		b, _ := json.Marshal(again.Cron)
		if !ok || string(a) != string(b) || `{"cron":`+string(a)+`}` != body {
			t.Fatal(string(a), string(b))
		}
	}
	for name, body := range map[string]string{
		"nothing": `{}`, "null": `{"cron":null}`, "list": `{"cron":[]}`,
		"no switch":  strings.Replace(good, `,"on":true`, "", 1),
		"unknown":    strings.Replace(good, `"on"`, `"approved":true,"on"`, 1),
		"twice":      strings.Replace(good, `"on"`, `"name":"b","on"`, 1),
		"foreign id": strings.Replace(good, `"name"`, `"id":"1","name"`, 1),
		"empty id":   strings.Replace(good, `"name"`, `"id":"","name"`, 1),
		"no limit":   strings.Replace(good, `,"limit":60`, "", 1),
		"words":      strings.Replace(good, `"limit"`, `"words":["sh"],"limit"`, 1),
		"job too":    strings.Replace(good, `{"cron"`, `{"jobId":"`+id+`","cron"`, 1),
	} {
		if _, ok := ParseDeployment(SaveCron+"_preview", []byte(body)); ok {
			t.Error("accepted", name)
		}
	}
	for _, op := range []string{RemoveCron, PauseCron, ResumeCron} {
		if in, ok := ParseDeployment(op+"_preview", []byte(`{"jobId":"`+id+`"}`)); !ok || in.CronJob != id {
			t.Error(op)
		}
		if _, ok := ParseDeployment(op+"_preview", []byte(good)); ok {
			t.Error(op, "brought a command")
		}
	}
	for body, want := range map[string]bool{`{"jobId":"` + id + `"}`: true, `{"jobId":"x"}`: false, `{}`: false, `{"jobId":"` + id + `","jobId":"` + id + `"}`: false} {
		if _, ok := CronTarget([]byte(body)); ok != want {
			t.Error(body)
		}
	}
}
