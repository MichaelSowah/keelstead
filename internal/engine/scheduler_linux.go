// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/client"
	"golang.org/x/sys/unix"
)

// Do not trust a wall-clock gap before the next minute. Hold only the
// idle PHP parent across the final tree check and init's TERM delivery.
// Even a descheduled writer cannot let a new tick fork in that interval.
func (d *Docker) drainLaravel(ctx context.Context, id string) error {
	init, err := d.schedulerInit(ctx, id)
	if err != nil {
		return err
	}
	for {
		pid, err := d.idleScheduler(ctx, id, init)
		if err != nil {
			return err
		}
		if pid != 0 {
			// Refuse a daemon whose PIDs are not in our view of this host.
			// The scheduler and init must share a private PID namespace.
			ns, a := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", init))
			childNS, b := os.Readlink(fmt.Sprintf("/proc/%d/ns/pid", pid))
			own, c := os.Readlink("/proc/self/ns/pid")
			if a != nil || b != nil || c != nil || ns != childNS || ns == own {
				return errSchedulerInspection
			}
			done, err := d.stopIdle(ctx, id, init, pid)
			if done || err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// The process list comes from the local daemon. Pin the child before
// rechecking its container and parent. Never signal a numeric host PID.
func (d *Docker) stopIdle(ctx context.Context, id string, init, pid int) (bool, error) {
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return false, errSchedulerInspection
	}
	defer unix.Close(fd)
	signal := func(sig unix.Signal) error { return unix.PidfdSendSignal(fd, sig, nil, 0) }
	current, err := d.idleScheduler(ctx, id, init)
	if err != nil || current != pid {
		return false, err
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if signal(unix.SIGSTOP) != nil {
		return false, errSchedulerInspection
	}
	held := true
	defer func() {
		if held {
			signal(unix.SIGCONT)
		}
	}()
	for {
		stopped, _, e := schedulerStatus(pid)
		if e != nil {
			return false, e
		}
		if stopped {
			break
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
	// A task may have started after the idle sample. Release the parent
	// immediately and wait for *all* tasks, including background shells.
	current, err = d.idleScheduler(ctx, id, init)
	if err != nil || current != pid {
		return false, err
	}
	if signal(0) != nil {
		return false, errSchedulerInspection
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	// Docker marks the container manually stopped and forwards TERM via
	// init. Never set a kill timeout. Wait until PHP has TERM pending
	// before continuing it, so no user code can run on the way out.
	result := make(chan error, 1)
	go func() {
		_, err := d.api.ContainerStop(ctx, id, client.ContainerStopOptions{Signal: "SIGTERM", Timeout: new(-1)})
		if err != nil {
			err = errors.New("Laravel scheduler stop incomplete")
		}
		result <- err
	}()
	for {
		select {
		case err := <-result:
			return true, err
		case <-time.After(time.Millisecond):
			_, pending, err := schedulerStatus(pid)
			if err != nil || pending {
				if signal(unix.SIGCONT) == nil {
					held = false
				}
				return true, <-result
			}
		}
	}
}

func schedulerStatus(pid int) (stopped, pending bool, err error) {
	b, e := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if e != nil {
		return false, false, errSchedulerInspection
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		name, v, _ := strings.Cut(line, ":")
		switch name {
		case "State":
			stopped = strings.HasPrefix(strings.TrimSpace(v), "T")
		case "SigPnd", "ShdPnd":
			mask, e := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			if e != nil {
				return false, false, errSchedulerInspection
			}
			pending = pending || mask&(1<<(unix.SIGTERM-1)) != 0
		}
	}
	return
}
