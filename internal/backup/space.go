// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

var ErrSpace = errors.New("backup storage unavailable or below reserve")

type SpaceNeed struct {
	Path  string
	Bytes uint64
}
type Capacity struct{ Device, Total, Available uint64 }
type probeKey struct{}

// WithCapacityProbe lets a test simulate an independent disk or pressure
// during a write without filling a real filesystem.
func WithCapacityProbe(ctx context.Context, probe func(string) (Capacity, error)) context.Context {
	return context.WithValue(ctx, probeKey{}, probe)
}

func (c Capacity) Reserve() uint64 {
	if c.Total == 0 {
		return 1 << 30
	}
	return max(uint64(1<<30), 1+(c.Total-1)/20)
}
func DiskCapacity(path string) (Capacity, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Capacity{}, err
	}
	var fs unix.Statfs_t
	if err = unix.Statfs(path, &fs); err != nil {
		return Capacity{}, err
	}
	unit := uint64(fs.Bsize)
	if unit == 0 || fs.Blocks > math.MaxUint64/unit || fs.Bavail > fs.Blocks {
		return Capacity{}, ErrSpace
	}
	return Capacity{uint64(info.Sys().(*syscall.Stat_t).Dev), fs.Blocks * unit, fs.Bavail * unit}, nil
}

// Room is what may still be written there without touching the reserve.
func Room(ctx context.Context, path string) (uint64, error) {
	probe, _ := ctx.Value(probeKey{}).(func(string) (Capacity, error))
	if probe == nil {
		probe = DiskCapacity
	}
	c, err := probe(path)
	if err != nil {
		return 0, err
	}
	return c.Available - min(c.Available, c.Reserve()), nil
}

// Already allocated scratch files are reflected in available space. Sum
// outstanding estimates on the same device before comparing to its reserve.
func CheckSpace(ctx context.Context, needs ...SpaceNeed) error {
	probe, _ := ctx.Value(probeKey{}).(func(string) (Capacity, error))
	if probe == nil {
		probe = DiskCapacity
	}
	booked := map[uint64]uint64{}
	for _, n := range needs {
		if err := ctx.Err(); err != nil {
			return err
		}
		c, err := probe(n.Path)
		if err != nil || c.Total == 0 || c.Available > c.Total {
			return fmt.Errorf("%w: cannot determine capacity for %s", ErrSpace, n.Path)
		}
		reserve := c.Reserve()
		used := booked[c.Device]
		if c.Available < reserve || used > c.Available-reserve || n.Bytes > c.Available-reserve-used {
			if n.Bytes > math.MaxUint64-reserve-used {
				return fmt.Errorf("%w: %s space estimate exceeds filesystem capacity", ErrSpace, n.Path)
			}
			return fmt.Errorf("%w: %s needs %d bytes free including %d bytes reserve, %d available", ErrSpace, n.Path, reserve+used+n.Bytes, reserve, c.Available)
		}
		booked[c.Device] = used + n.Bytes
	}
	return nil
}

type guardedWriter struct {
	ctx context.Context
	dir string
	dst io.Writer
}

func GuardWrites(ctx context.Context, dir string, dst io.Writer) io.Writer {
	return guardedWriter{ctx, dir, dst}
}
func (w guardedWriter) Write(p []byte) (int, error) {
	if err := CheckSpace(w.ctx, SpaceNeed{w.dir, uint64(len(p)) + 65536}); err != nil {
		return 0, err
	}
	n, err := w.dst.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return n, errors.Join(ErrSpace, err)
	}
	return n, nil
}
