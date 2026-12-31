// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package agent

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/keelstead/keelstead/internal/management"
	"github.com/keelstead/keelstead/internal/site"
)

// Submit every action through the agent as the console does. A missing
// password or name is refused, and one that is not needed is never asked for.
func TestActionRequirements(t *testing.T) {
	id := uuid.NewString()
	const image = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	type M = map[string]any
	stage := M{"stageDomain": "copy.test", "baselineId": id}
	php := site.DefaultPHP()
	php.Directives = []site.Directive{{Name: "precision", Value: 10}}
	for _, tc := range []struct {
		op    string
		body  M
		extra M
		want  []string
	}{
		{op: "start"}, {op: "stop"}, {op: "restart"}, {op: "uploads-enable"},
		{op: "publish", body: M{"domain": "shop.example.org"}},
		{op: "memory", body: M{"memoryMiB": 512}},
		{op: "runtime", body: M{"port": 3000, "healthPath": "/up", "memoryMiB": 512, "graceSeconds": 30, "restart": true}},
		{op: "runtime", body: M{"graceSeconds": 30}},
		{op: "runtime", body: M{"php": php, "restart": true}},
		{op: "launch", body: M{"digest": image}},
		{op: "launch", body: M{"digest": image, "port": 3000}},
		{op: "update", body: M{"digest": image, "backup": true}},
		{op: "update", body: M{"digest": image, "port": 3000, "healthPath": "/up"}},
		{op: "discard", body: M{"candidateId": id}},
		{op: "activate", body: M{"candidateId": id, "visibility": "local"}},
		{op: "activate", body: M{"candidateId": id, "visibility": "public"}, extra: M{"publish": true}, want: []string{"domain", "password"}},
		{op: "approve-repository", body: M{"repository": "ghcr.io/team/demo"}},
		{op: "approve-origin", body: M{"origin": "https://example.test"}, want: []string{"domain", "password"}},
		{op: "commands-save", body: M{"commandSet": M{"migration": nil, "commands": []M{{"text": "php glueful cache:clear", "limit": 5}}}}, want: []string{"password"}},
		{op: "commands-save", body: M{"commandSet": M{"migration": M{"text": "php glueful migrate:run", "limit": 15}, "commands": []M{}}}, want: []string{"password"}},
		{op: "folders-save", body: M{"folders": []M{{"path": "storage", "kind": "kept", "leaveOut": []string{"logs"}}}}},
		{op: "folder-delete", body: M{"path": "storage"}, want: []string{"password"}},
		{op: "wordpress-updates", body: M{"updates": false}, want: []string{"password"}},
		{op: "cron-save", body: M{"cron": M{"name": "Reports", "schedule": "0 6 * * *", "command": M{"text": "php glueful reports:send", "limit": 60}, "on": true}}, want: []string{"password"}},
		{op: "cron-remove", body: M{"jobId": id}}, {op: "cron-pause", body: M{"jobId": id}}, {op: "cron-resume", body: M{"jobId": id}},
		{op: "ci-allow", body: M{"keyId": testDigest}, want: []string{"password"}}, {op: "ci-commands-on", want: []string{"password"}},
		{op: "sftp-add", body: M{"sftp": M{"username": "media", "label": "a", "home": "/uploads", "publicKey": "ssh-ed25519 AAAA"}}, want: []string{"password"}},
		{op: "sftp-key", body: M{"sftp": M{"username": "media", "label": "a", "home": "/uploads", "publicKey": "ssh-ed25519 AAAA"}}, want: []string{"password"}},
		{op: "sftp-on", body: M{"sftp": M{"username": "media"}}, want: []string{"password"}},
		{op: "update", body: M{"digest": image, "backup": true, "omit": []int{0, 2}}},
		{op: "database-create", body: M{"name": "orders"}},
		{op: "database-user-add", body: M{"database": "orders", "name": "anna", "permission": "write"}, want: []string{"password"}},
		{op: "database-user-password", body: M{"database": "orders", "name": "anna"}, want: []string{"password"}},
		{op: "database-user-remove", body: M{"database": "orders", "name": "anna"}},
		{op: "database-app-password", body: M{"database": "orders"}},
		{op: "env-unset", body: M{"name": "VALUE"}, want: []string{"password"}},
		{op: "worker-enable", body: M{"group": "default", "replicas": 1, "definitionId": "laravel-queue-v1", "drainSeconds": 30}},
		{op: "worker-save", body: M{"group": "default", "replicas": 1, "definitionId": "laravel-queue-v1", "queues": "high,default", "drainSeconds": 30}},
		{op: "worker-save", body: M{"group": "default", "replicas": 1, "definitionId": "own", "command": "php glueful queue:work", "drainSeconds": 30}, want: []string{"password"}},
		{op: "worker-disable", body: M{"group": "default"}},
		{op: "worker-scale", body: M{"group": "default", "replicas": 2}},
		{op: "scheduler-enable", body: M{"definitionId": "laravel-scheduler-v1", "drainSeconds": 30}},
		{op: "scheduler-disable"},
		{op: "site-schedule", body: M{"daily": "02:00", "mode": "offsite"}},
		{op: "site-schedule", body: M{"daily": "02:00", "mode": "local"}, want: []string{"password"}},
		{op: "site-schedule", body: M{"schedule": M{"frequency": "Weekly", "time": "02:00", "weekday": "Sunday", "retention": 14, "enabled": true}, "mode": "offsite"}},
		{op: "site-schedule", body: M{"schedule": M{"frequency": "Hourly", "minute": 5, "retention": 7, "enabled": true}, "mode": "offsite"}, want: []string{"password"}},
		{op: "site-unschedule", want: []string{"password"}},
		{op: "site-backup-offsite"},
		{op: "site-push", body: M{"archiveId": id}}, {op: "site-verify", body: M{"archiveId": id}},
		{op: "retire", extra: M{"consent": true}, want: []string{"domain", "password"}},
		{op: "stage-retire", extra: M{"consent": true}},
		{op: "stage-copy-uploads", extra: M{"consent": true}, want: []string{"password"}},
		{op: "stage-copy-uploads", body: M{"path": "storage"}, extra: M{"consent": true}, want: []string{"password"}},
		{op: "stage-promote", extra: M{"schemaUnchanged": true}, want: []string{"domain"}},
		{op: "stage-prepare", body: M{"stageDomain": "copy.test"}},
		{op: "stage-create", body: stage},
		{op: "stage-seed", body: M{"stageDomain": "copy.test", "baselineId": id, "policyId": id}, want: []string{"password"}},
		{op: "stage-seed", body: M{"stageDomain": "copy.test", "baselineId": id, "full": true}, want: []string{"password"}},
		{op: "stage-launch", body: M{"digest": image}},
		{op: "stage-activate", body: M{"candidateId": id, "visibility": "local"}},
		{op: "stage-discard", body: M{"candidateId": id}},
		{op: "stage-memory", body: M{"memoryMiB": 512}},
		{op: "stage-runtime", body: M{"port": 3000, "restart": true}},
		{op: "stage-runtime", body: M{"php": php, "restart": true}},
		{op: "stage-root", body: M{"folder": "web"}},
		{op: "stage-approve-repository", body: M{"repository": "ghcr.io/team/demo"}},
		{op: "stage-approve-origin", body: M{"origin": "https://example.test"}, want: []string{"domain", "password"}},
	} {
		t.Run(tc.op, func(t *testing.T) {
			l, h, r := actionLab(t)
			l.queue.host = &pairedFixture{h}
			body := func(more ...M) []byte {
				out := M{}
				for _, m := range append([]M{tc.body}, more...) {
					for k, v := range m {
						out[k] = v
					}
				}
				data, _ := json.Marshal(out)
				return data
			}
			preview := r
			preview.Action, preview.Key, preview.Body = tc.op+"_preview", "", body()
			got := l.check(preview, "deployment_preview").Deployment.Requires
			if got == nil || !slices.Equal(got, tc.want) && len(got)+len(tc.want) > 0 {
				t.Fatal("asks for", got, "approved", tc.want)
			}
			plan := M{"expectedRevision": 3, "planDigest": testDigest}
			if tc.op == copyUploads {
				plan["expectedRevision"] = 0
			}
			r.Action = tc.op
			r.Body = body(tc.extra, plan, M{"typedDomain": "two.test"})
			l.check(r, "invalid")
			r.Body = body(tc.extra, plan)
			if slices.Contains(tc.want, "domain") {
				l.check(r, "invalid")
				r.Body = body(tc.extra, plan, M{"typedDomain": "one.test"})
			}
			if slices.Contains(tc.want, "password") {
				l.check(r, "reauth_required")
				v := r
				v.Action, v.Target, v.Body = "reauth", "", nil
				v.Verification = &management.Verification{Environment: r.Target, Operation: tc.op, Plan: testDigest}
				v.Password = []byte(testPassword)
				l.check(v, "verified")
			}
			l.check(r, "accepted")
		})
	}
}

// pairedFixture binds staging and copy actions as the host does.
type pairedFixture struct{ *actionFixture }

func (f *pairedFixture) ManagementDeployment(ctx context.Context, id, op string, in management.Selection) (management.DeploymentPlan, Binding, error) {
	p, b, e := f.actionFixture.ManagementDeployment(ctx, id, op, in)
	other := uuid.NewString()
	switch {
	case management.ScheduleAction(op):
		p.Timer = &management.TimerIntent{}
	case op == copyUploads:
		p.StageDomain = "source.test"
		p.Revision = 0
		b.Source = &UploadSource{Version: 1, Production: other, ProductionRevision: 1, Baseline: other}
	case op == "stage-create" || op == "stage-seed":
		b.Pair = &Pair{Version: 1, Production: id, ProductionRevision: 3, Stage: other, Baseline: uuid.NewString(), Claim: in.StageDomain}
	case op == "stage-promote":
		b.Pair = &Pair{Version: 1, Production: id, ProductionRevision: 3, Stage: other, StageRevision: 1, Baseline: uuid.NewString()}
	case paired(op):
		b.Pair = &Pair{Version: 1, Production: other, ProductionRevision: 1, Stage: id, StageRevision: 3, Baseline: uuid.NewString()}
	}
	return p, b, e
}
