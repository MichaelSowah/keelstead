// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bufio"
	"context"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/keelstead/keelstead/internal/inventory"
	"github.com/keelstead/keelstead/internal/management"
	"golang.org/x/sys/unix"
)

// Test seams for the host's own files.
var (
	procDir   = "/proc"
	osRelease = "/etc/os-release"
	hostName  = os.Hostname
	cpuWait   = func(ctx context.Context) error {
		t := time.NewTimer(250 * time.Millisecond)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			return nil
		}
	}
)

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

// ManagementServer reads the host's facts and current usage. It sends no
// addresses, process names or file contents: only fixed codes and numbers.
func (m SiteManager) ManagementServer(ctx context.Context) (out management.ServerFacts, err error) {
	out.System, out.CPUs = "other", runtime.NumCPU()
	if name, e := hostName(); e == nil && len(name) <= 253 && hostLabel.MatchString(name) {
		out.Hostname = name
	}
	if b, e := os.ReadFile(osRelease); e == nil && ubuntu24(string(b)) {
		out.System = "ubuntu-24.04"
	}
	out.Memory = memoryUsage()
	out.Disk = diskUsage(m.host.data)
	out.Load1 = loadAverage()
	out.CPUPercent, err = cpuPercent(ctx)
	return out, err
}

// ManagementServerSettings reads the inventory schema and whether the
// off-host recovery export went to a confirmed download or mounted storage.
func (m SiteManager) ManagementServerSettings(ctx context.Context) (out management.ServerSettings, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, h inventory.Server) error {
		out.Recovery = "confirmed"
		if h.RecoveryDir != "" {
			out.Recovery = "mounted"
		}
		out.InventorySchema, err = db.BackupSchema()
		return err
	})
	return out, err
}

// InventorySchema and CredentialNames answer the agent's questions about
// two-factor login. Both only read.
func (m SiteManager) InventorySchema(ctx context.Context) (v int, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		v, err = db.BackupSchema()
		return err
	})
	return v, err
}

func (m SiteManager) CredentialNames(ctx context.Context) (names []string, err error) {
	err = m.inventoryContext(ctx, false, func(db *inventory.Store, _ inventory.Server) error {
		names, err = db.CredentialNames(ctx)
		return err
	})
	return names, err
}

func memoryUsage() *management.Usage {
	f, err := os.Open(filepath.Join(procDir, "meminfo"))
	if err != nil {
		return nil
	}
	defer f.Close()
	kb := map[string]int64{}
	for s := bufio.NewScanner(f); s.Scan(); {
		fields := strings.Fields(s.Text())
		if len(fields) == 3 && fields[2] == "kB" {
			if v, e := strconv.ParseInt(fields[1], 10, 64); e == nil && v >= 0 && v < math.MaxInt64>>10 {
				kb[strings.TrimSuffix(fields[0], ":")] = v
			}
		}
	}
	total, ok1 := kb["MemTotal"]
	free, ok2 := kb["MemAvailable"]
	if !ok1 || !ok2 || total == 0 || free > total {
		return nil
	}
	return &management.Usage{UsedBytes: (total - free) << 10, TotalBytes: total << 10}
}

func diskUsage(path string) *management.Usage {
	var fs unix.Statfs_t
	if unix.Statfs(path, &fs) != nil {
		return nil
	}
	unit := uint64(fs.Bsize)
	if unit == 0 || fs.Blocks == 0 || fs.Blocks > math.MaxInt64/unit || uint64(fs.Bfree) > uint64(fs.Blocks) {
		return nil
	}
	total := uint64(fs.Blocks) * unit
	return &management.Usage{UsedBytes: int64(total - uint64(fs.Bfree)*unit), TotalBytes: int64(total)}
}

func loadAverage() *float64 {
	b, err := os.ReadFile(filepath.Join(procDir, "loadavg"))
	if err != nil {
		return nil
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return nil
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || v < 0 || v > 1e6 || math.IsNaN(v) {
		return nil
	}
	return &v
}

// cpuPercent compares two samples of the busy and idle time.
func cpuPercent(ctx context.Context) (*float64, error) {
	busy1, total1, ok := cpuTimes()
	if !ok {
		return nil, nil
	}
	if err := cpuWait(ctx); err != nil {
		return nil, err
	}
	busy2, total2, ok := cpuTimes()
	if !ok || total2 <= total1 || busy2 < busy1 {
		return nil, nil
	}
	v := math.Round(float64(busy2-busy1)/float64(total2-total1)*1000) / 10
	return &v, nil
}

func cpuTimes() (busy, total uint64, ok bool) {
	b, err := os.ReadFile(filepath.Join(procDir, "stat"))
	if err != nil {
		return 0, 0, false
	}
	line, _, _ := strings.Cut(string(b), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	// user nice system idle iowait irq softirq steal; guest time is
	// already counted in user.
	for i, f := range fields[1:min(len(fields), 9)] {
		v, err := strconv.ParseUint(f, 10, 64)
		if err != nil || total > math.MaxUint64-v {
			return 0, 0, false
		}
		total += v
		if i != 3 && i != 4 {
			busy += v
		}
	}
	return busy, total, total > 0
}
