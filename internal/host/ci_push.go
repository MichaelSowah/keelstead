// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/keelstead/keelstead/internal/agent"
	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
)

// The process of the SSH connection does not deploy itself. It asks the agent for
// a job and then only watches it, so nothing depends on the connection.

var (
	// ciHandOver is how long it tries to reach the agent, which can be starting
	// again after an upgrade.
	ciHandOver = 2 * time.Minute
	// ciFollow is how long CI waits for the end of its job.
	ciFollow = time.Hour
)

type pushReportKey struct{}

// WithPushReport hears each step of a push, one line at a time. The lines have
// only fixed words, numbers and codes, never the text or the output of a command.
func WithPushReport(ctx context.Context, line func(string)) context.Context {
	return context.WithValue(ctx, pushReportKey{}, line)
}

func reportPush(ctx context.Context, line string) {
	if report, ok := ctx.Value(pushReportKey{}).(func(string)); ok {
		report(line)
	}
}

func (m SiteManager) askAgent(in agent.Message) (agent.Reply, error) {
	in.Version = agent.Version
	if m.tools.agent != nil {
		return m.tools.agent(in)
	}
	return agent.Call(agent.Socket, in)
}

// tell reports what the check found. None of it stops the deployment.
func (r *CIReceived) tell(ctx context.Context, check management.FileCheck) {
	for _, n := range check.Notices {
		reportPush(ctx, "The check found: "+n.Code+".")
	}
	_ = r.m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.ActiveEnvironment(ctx, r.g.SiteID)
		if err != nil {
			return err
		}
		next, err := r.m.image(s.Type, r.m.release(s))
		if err == nil && s.Active.FromFiles() && next.Image != s.Active.Image {
			if s.Type == "node" {
				reportPush(ctx, "The new version gets another Node.js image than the one online: newer_node_image.")
			} else {
				reportPush(ctx, "The new version gets another PHP image than the one online: newer_php_image.")
			}
		}
		return err
	})
}

// push hands the row to the agent, releases the folder and waits for the end.
func (r *CIReceived) push(ctx context.Context, in agent.CIDeployment) (out CIResult, err error) {
	if err = r.m.handOver(ctx, r.ID, in); err != nil {
		return out, r.fail(ctx, err)
	}
	_ = r.close()
	v, err := r.m.followPush(ctx, r.ID)
	if err != nil {
		return out, err
	}
	return r.m.pushResult(r.g, v)
}

// handOver asks the agent for the job until it has one. After an error there is
// none and never will be.
func (m SiteManager) handOver(ctx context.Context, id string, in agent.CIDeployment) error {
	if err := m.atOnce(ctx, func(db *inventory.Store) error { return db.HandCIFiles(id) }); err != nil {
		return err
	}
	end := inventory.CIEnd{Reason: string(CINeedsOperator), Code: "unavailable"}
	for start := time.Now(); ; {
		_, err := m.askAgent(agent.Message{Action: "ci", ID: id, CI: &in})
		if err == nil {
			return nil
		}
		var answer agent.Answer
		if errors.As(err, &answer) && answer != "agent_stopping" {
			if ciExact.MatchString(string(answer)) {
				end.Code = string(answer)
			}
			end.Reason = string(pushReason(end.Code, false, false))
			break
		}
		// It may have the job without our knowing. The same ID makes no second one.
		if time.Since(start) >= ciHandOver {
			break
		}
		if sleep(ctx, ciLook) != nil {
			end = inventory.CIEnd{Reason: string(CIInterrupted)}
			break
		}
	}
	short, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	dropped := false
	if err := m.atOnce(short, func(db *inventory.Store) (err error) { dropped, err = db.DropCIFiles(id, end); return err }); err != nil {
		return err
	}
	if !dropped {
		return nil // The job began after all, or is over already.
	}
	if end.Code != "" {
		reportPush(ctx, "The exact reason is "+end.Code+".")
	}
	return CIReason(end.Reason)
}

// followPush reports the steps of a job until its end.
func (m SiteManager) followPush(ctx context.Context, id string) (v inventory.CIFiles, err error) {
	ctx, cancel := context.WithTimeout(ctx, ciFollow)
	defer cancel()
	said := map[string]bool{}
	for {
		v, err = m.settlePush(ctx, id)
		for _, line := range m.pushSteps(ctx, id) {
			if !said[line] {
				said[line] = true
				reportPush(ctx, line)
			}
		}
		if err == nil && v.ID == "" {
			return v, CINeedsOperator // Somebody deleted the site.
		}
		if err == nil && v.State != inventory.CIFilesRunning {
			if v.Code != "" {
				reportPush(ctx, "The exact reason is "+v.Code+".")
			}
			return v, nil
		}
		if sleep(ctx, ciLook) != nil {
			return v, CIStillRunning
		}
	}
}

// settlePush reads a row. If its job is over without having said so, the row gets
// its end now.
func (m SiteManager) settlePush(ctx context.Context, id string) (v inventory.CIFiles, err error) {
	read := func() error {
		return m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
			v, err = db.SentByCI(id)
			return err
		})
	}
	if err = read(); err != nil || v.State != inventory.CIFilesRunning || !v.Handed || m.host.works(id) {
		return v, err
	}
	reply, e := m.askAgent(agent.Message{Action: "get", ID: id})
	switch {
	case errors.Is(e, agent.UnknownJob):
		if err = m.atOnce(ctx, func(db *inventory.Store) error {
			_, err := db.DropCIFiles(id, inventory.CIEnd{Reason: string(CIInterrupted)})
			return err
		}); err != nil {
			return v, err
		}
	case e != nil || reply.Job == nil || reply.Job.Finished == "":
		return v, nil
	default:
		m.endPush(id, agent.Result{State: reply.Job.State, Info: reply.Job.Result}, "", false)
	}
	return v, read()
}

// pushRuns settles what CI sent for a site and reports if a job still runs.
func (m SiteManager) pushRuns(ctx context.Context, siteID string) (runs bool, err error) {
	var list []inventory.CIFiles
	if err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) (err error) {
		list, err = db.RunningCIFiles(siteID)
		return err
	}); err != nil {
		return false, err
	}
	for _, v := range list {
		if !v.Handed {
			continue
		}
		if v, err = m.settlePush(ctx, v.ID); err != nil {
			return true, err
		}
		runs = runs || v.State == inventory.CIFilesRunning
	}
	return runs, nil
}

func (m SiteManager) noPushRuns(ctx context.Context, siteID string) error {
	runs, err := m.pushRuns(ctx, siteID)
	if err == nil && runs {
		err = CIBusy
	}
	return err
}

// pushSteps are the lines for all that a job has done until now.
func (m SiteManager) pushSteps(ctx context.Context, id string) (lines []string) {
	list, err := m.BackupHistory()
	for _, a := range list {
		if err != nil || a.RequestID != id {
			continue
		}
		lines = append(lines, "Makes a backup.")
		if a.State != "complete" {
			continue
		}
		lines = append(lines, "The backup is complete.")
		if kept, more := m.BackupWarnings(a.Archive); len(kept)+more > 0 {
			lines = append(lines, "The backup lacks some files: partial_backup.")
		}
	}
	_ = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		if c, err := db.RequestChange(id); err != nil {
			return err
		} else if c.ID != "" && !slices.ContainsFunc(c.Stages, func(v inventory.PlannedStage) bool { return v.Name == "backup" }) {
			lines = append(lines, management.CINoBackup)
		}
		u, err := db.UpdateSteps(id)
		if err != nil || u.Candidate == "" {
			return err
		}
		lines = append(lines, "Starts the new version. The earlier one stays online.")
		runs, err := db.RequestFileRuns(id)
		if err != nil {
			return err
		}
		for i, r := range runs {
			if r.State == inventory.StepOK {
				lines = append(lines, fmt.Sprintf("Command %d of %d that creates files finished.", i+1, len(runs)))
			}
		}
		if u.Step == "ready" || u.Switched {
			lines = append(lines, "The new version passed its checks.")
		}
		v, err := db.RequestVersion(id)
		if err != nil {
			return err
		}
		for i, c := range v.Steps {
			if c.State == inventory.StepOK {
				lines = append(lines, fmt.Sprintf("Command %d of %d finished.", i+1, len(v.Steps)))
			}
		}
		if u.Switched {
			lines = append(lines, "The new version is online.")
		}
		return nil
	})
	return lines
}

// pushResult is the answer to CI when its job is over.
func (m SiteManager) pushResult(g Grant, v inventory.CIFiles) (out CIResult, err error) {
	if v.State != inventory.CIFilesDone {
		if v.Reason == string(CIStopped) {
			return out, inventory.CIStoppedKey
		}
		return out, ciEnd{CIReason(v.Reason), v.Code}
	}
	// Another version may be online by now, and the key may be stopped.
	if out, err = m.CIStatus(g); err != nil || out.Job != v.Job {
		out = CIResult{Revision: v.Expected + 1, Image: v.Image, Job: v.Job, State: g.Mode + "-active", Domain: g.Domain}
	}
	out.Commit, out.SHA256, out.Last = v.Revision, v.SHA256, nil
	return out, nil
}

// pushesImage reports that an image goes through the agent: only that can make a
// backup and run commands. Without the switch, nothing changes for a site.
func (m SiteManager) pushesImage(ctx context.Context, g Grant, image string, expected int64) (job bool, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		s, err := db.Site(g.Domain)
		if err != nil {
			return err
		}
		// What it refuses is refused in the usual order.
		if g.check(s) != nil || s.Revision == 0 || s.Active.FromFiles() {
			return nil
		}
		if job, err = db.CICommands(s.ID); err != nil || !job {
			return err
		}
		if err = g.allowed(db); err != nil {
			return err
		}
		if err = s.Allows(image); err != nil {
			return err
		}
		if s.Revision != expected {
			return CIOldRevision
		}
		return nil
	})
	return job, err
}

func (m SiteManager) pushImage(ctx context.Context, g Grant, image string, expected int64) (out CIResult, err error) {
	r, err := m.openSending(ctx, g, CIRequest{Revision: expected})
	if err != nil {
		return out, ciError(ctx, err)
	}
	if err = m.noPushRuns(ctx, g.SiteID); err == nil {
		err = m.atOnce(ctx, func(db *inventory.Store) error {
			return db.BeginCIFiles(inventory.CIFiles{ID: r.ID, SiteID: g.SiteID, Fingerprint: g.Actor, Expected: expected, Image: image})
		})
	}
	if err != nil {
		return out, ciError(ctx, errors.Join(err, r.close()))
	}
	return r.push(ctx, agent.CIDeployment{Site: g.SiteID, Key: g.Actor, Image: image})
}
