// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package host

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/keelstead/keelstead/internal/management"
)

// The metric history is one fixed-size file: a header, then one slot per
// minute for seven days. Minute m lives in slot m % historySlots, so the
// newest minute overwrites the oldest and the file never grows. A slot whose
// checksum or minute does not match is treated as empty.
const (
	historySlots  = 7 * 24 * 60
	historyHeader = 16
	historySlot   = 24
	historySize   = historyHeader + historySlots*historySlot
	noReading16   = math.MaxUint16
	noReading32   = math.MaxUint32
)

var historyMagic = []byte("KSMH\x00\x00\x00\x01")

// metricSample is one minute. Percentages and load are hundredths; a missing
// reading is the type's maximum.
type metricSample struct {
	Minute            int64
	CPU, Memory, Disk uint16
	Load              uint32
}

func (l layout) historyPath() string { return filepath.Join(l.data, "metrics", "history.bin") }

// openHistory opens the file for reading and writing, recreating it when it
// is missing, the wrong size or not a history file.
func openHistory(path string) (*os.File, error) {
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if info, err := os.Lstat(filepath.Dir(path)); err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("metrics directory must be a private directory")
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	head := make([]byte, historyHeader)
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && info.Size() == historySize {
		if _, err = f.ReadAt(head, 0); err == nil && validHistory(head) {
			return f, nil
		}
	}
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("metric history is not a regular file")
	}
	if err == nil {
		// Start fresh: a damaged file never stops the agent.
		copy(head, historyMagic)
		binary.BigEndian.PutUint32(head[8:], historySlots)
		binary.BigEndian.PutUint32(head[12:], historySlot)
		if err = f.Truncate(0); err == nil {
			if err = f.Truncate(historySize); err == nil {
				_, err = f.WriteAt(head, 0)
			}
		}
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func validHistory(head []byte) bool {
	return bytes.Equal(head[:8], historyMagic) &&
		binary.BigEndian.Uint32(head[8:]) == historySlots && binary.BigEndian.Uint32(head[12:]) == historySlot
}

func (s metricSample) encode() []byte {
	b := make([]byte, historySlot)
	binary.BigEndian.PutUint64(b, uint64(s.Minute))
	binary.BigEndian.PutUint16(b[8:], s.CPU)
	binary.BigEndian.PutUint16(b[10:], s.Memory)
	binary.BigEndian.PutUint16(b[12:], s.Disk)
	binary.BigEndian.PutUint32(b[16:], s.Load)
	binary.BigEndian.PutUint32(b[20:], crc32.ChecksumIEEE(b[:20]))
	return b
}

func decodeSample(b []byte, slot int64) (metricSample, bool) {
	s := metricSample{
		Minute: int64(binary.BigEndian.Uint64(b)),
		CPU:    binary.BigEndian.Uint16(b[8:]), Memory: binary.BigEndian.Uint16(b[10:]), Disk: binary.BigEndian.Uint16(b[12:]),
		Load: binary.BigEndian.Uint32(b[16:]),
	}
	ok := s.Minute > 0 && s.Minute%historySlots == slot && binary.BigEndian.Uint32(b[20:]) == crc32.ChecksumIEEE(b[:20])
	return s, ok
}

func writeSample(path string, s metricSample) error {
	f, err := openHistory(path)
	if err != nil {
		return err
	}
	_, err = f.WriteAt(s.encode(), historyHeader+(s.Minute%historySlots)*historySlot)
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}

// readSamples returns the minutes in (end-minutes, end], by minute. It never
// creates or repairs the file. Only the writer does, or the two could wipe
// each other's first minute.
func readSamples(path string, end int64, minutes int) (map[int64]metricSample, error) {
	out := map[int64]metricSample{}
	if err := private(filepath.Dir(path), true); os.IsNotExist(err) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	// The writer may be starting a fresh file right now. Until its header and
	// full size are there, nothing is recorded.
	b := make([]byte, historySize+1)
	n, err := io.ReadFull(f, b)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	if n != historySize || !validHistory(b[:historyHeader]) {
		return out, nil
	}
	for m := end - int64(minutes) + 1; m <= end; m++ {
		slot := m % historySlots
		if s, ok := decodeSample(b[historyHeader+slot*historySlot:][:historySlot], slot); ok && s.Minute == m {
			out[m] = s
		}
	}
	return out, nil
}

func hundredths16(v *float64) uint16 {
	if v == nil || *v < 0 || *v > 100 {
		return noReading16
	}
	return uint16(math.Round(*v * 100))
}

func percentOf(u *management.Usage) *float64 {
	if u == nil {
		return nil
	}
	v := float64(u.UsedBytes) / float64(u.TotalBytes) * 100
	return &v
}

// sampleNow takes one minute's readings. CPU is the busy share since the
// previous sample's counters, so it covers the whole minute.
func (m SiteManager) sampleNow(now time.Time, busy, total *uint64) metricSample {
	s := metricSample{Minute: now.Unix() / 60, CPU: noReading16, Load: noReading32}
	if b, t, ok := cpuTimes(); ok {
		if *total > 0 && t > *total && b >= *busy {
			v := float64(b-*busy) / float64(t-*total) * 100
			s.CPU = hundredths16(&v)
		}
		*busy, *total = b, t
	}
	s.Memory = hundredths16(percentOf(memoryUsage()))
	s.Disk = hundredths16(percentOf(diskUsage(m.host.data)))
	if l := loadAverage(); l != nil && *l*100 < noReading32 {
		s.Load = uint32(math.Round(*l * 100))
	}
	return s
}

// recordHistory writes one sample per tick until ctx ends. A failed write
// is retried at the next tick: history never stops the agent.
func (m SiteManager) recordHistory(ctx context.Context, tick <-chan time.Time) {
	var busy, total uint64
	_ = m.sampleNow(time.Now(), &busy, &total)
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick:
			_ = writeSample(m.host.historyPath(), m.sampleNow(now, &busy, &total))
		}
	}
}

var historyNow = time.Now

// ManagementHistory averages a range into 60 points, oldest first.
func (m SiteManager) ManagementHistory(ctx context.Context, rangeCode string) (out management.MetricHistory, err error) {
	minutes := management.HistoryRanges[rangeCode]
	if minutes == 0 {
		return out, errors.New("unknown history range")
	}
	if err = ctx.Err(); err != nil {
		return
	}
	end := historyNow().UTC().Truncate(time.Minute)
	samples, err := readSamples(m.host.historyPath(), end.Unix()/60, minutes)
	if err != nil {
		return
	}
	step := minutes / 60
	out = management.MetricHistory{Range: rangeCode, End: end.Format(time.RFC3339), StepSeconds: step * 60, Points: make([]*management.MetricPoint, 60)}
	first := end.Unix()/60 - int64(minutes) + 1
	for i := range out.Points {
		var sums, counts [4]float64
		for minute := first + int64(i*step); minute < first+int64((i+1)*step); minute++ {
			s, ok := samples[minute]
			if !ok {
				continue
			}
			for j, v := range [4]uint32{uint32(s.CPU), uint32(s.Memory), uint32(s.Disk), s.Load} {
				if j < 3 && v != noReading16 || j == 3 && v != noReading32 {
					sums[j] += float64(v) / 100
					counts[j]++
				}
			}
		}
		if counts == [4]float64{} {
			continue
		}
		avg := func(j int) *float64 {
			if counts[j] == 0 {
				return nil
			}
			v := math.Round(sums[j]/counts[j]*100) / 100
			return &v
		}
		out.Points[i] = &management.MetricPoint{CPUPercent: avg(0), MemoryPercent: avg(1), DiskPercent: avg(2), Load1: avg(3)}
	}
	return
}
