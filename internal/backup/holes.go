// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// A file can say that it has a terabyte and take nothing on the disk: the rest
// of it are holes, which read as zeros. An archive, the scratch file and a
// restore must not write those zeros, or one site fills the disk of all.
//
// So such a file is saved as parts: the place and the length of some data, eight
// bytes each, then the data. The last part has no data, and its place is the
// size of the file. The digest in the manifest covers all of this. The member
// has a type of its own, which every earlier version refuses.
const typeHoles = 'H'

const (
	partHead = 16
	partData = 1 << 20
	// uploadHoles is how much of an upload may be holes until it is saved as
	// parts. With less, the archive of a finished image has what it always had.
	uploadHoles = 64 << 20
)

var errHoles = errors.New("invalid file with holes in a backup")

// hasHoles reports more than least bytes of holes in an open file.
func hasHoles(f *os.File, st *unix.Stat_t, least int64) (bool, error) {
	if st.Size-takes(st) <= least {
		return false, nil
	}
	// A disk that compresses has few blocks without any hole.
	var holes int64
	for at := int64(0); at < st.Size; {
		start, end, err := nextData(f, at, st.Size)
		if err != nil {
			return false, err
		}
		if holes += start - at; holes > least {
			return true, nil
		}
		at = end
	}
	return false, nil
}

// takes is what a file has on the disk, without its holes.
func takes(st *unix.Stat_t) int64 { return min(st.Size, st.Blocks*512) }

// nextData finds the next data at or after at. Without any it returns size.
func nextData(f *os.File, at, size int64) (start, end int64, err error) {
	start, err = unix.Seek(int(f.Fd()), at, unix.SEEK_DATA)
	if errors.Is(err, unix.ENXIO) {
		return size, size, nil
	}
	if err == nil {
		end, err = unix.Seek(int(f.Fd()), start, unix.SEEK_HOLE)
	}
	switch {
	case errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP):
		return at, size, nil // This disk does not know. Everything is data.
	case errors.Is(err, unix.ENXIO):
		return size, size, nil // The file became smaller.
	case err != nil:
		return 0, 0, err
	}
	return min(start, size), min(end, size), nil
}

// saveParts writes the data of a file up to size. It returns how much that is
// with all heads, and where the file ended.
func saveParts(ctx context.Context, dst io.Writer, f *os.File, size int64) (total, last int64, err error) {
	buf := make([]byte, partHead+partData)
	part := func(at int64, n int) error {
		binary.BigEndian.PutUint64(buf, uint64(at))
		binary.BigEndian.PutUint64(buf[8:], uint64(n))
		n, err := dst.Write(buf[:partHead+n])
		total += int64(n)
		return err
	}
	at := int64(0)
	for at < size {
		start, end, err := nextData(f, at, size)
		if err != nil {
			return total, at, err
		}
		for at = start; at < end; {
			if err = ctx.Err(); err != nil {
				return total, at, err
			}
			n, err := f.ReadAt(buf[partHead:partHead+min(partData, end-at)], at)
			if err != nil && err != io.EOF {
				return total, at, err
			}
			if n == 0 { // Somebody cut it off, and it ends here.
				return total, at, part(at, 0)
			}
			if err = part(at, n); err != nil {
				return total, at, err
			}
			at += int64(n)
		}
	}
	return total, size, part(size, 0)
}

// stageFile copies a file to scratch, because its size stands before it in the
// archive. A file that grows ends where it did at the start, as a log should. It
// says if the file became shorter meanwhile.
func stageFile(ctx context.Context, scratch io.ReadWriteSeeker, f *os.File, st *unix.Stat_t, least int64) (n int64, holes, short bool, err error) {
	if _, err = scratch.Seek(0, io.SeekStart); err != nil {
		return
	}
	if holes, err = hasHoles(f, st, least); err != nil {
		return
	}
	if holes {
		var end int64
		n, end, err = saveParts(ctx, scratch, f, st.Size)
		short = end < st.Size
	} else {
		n, err = io.CopyN(scratch, f, st.Size)
		if short = err == io.EOF; short {
			err = nil
		}
	}
	if err == nil {
		_, err = scratch.Seek(0, io.SeekStart)
	}
	return
}

// HashUpload is what an archive has of an upload with holes, without its name. It
// reports nothing for any other file: that one is saved as it is.
func HashUpload(ctx context.Context, f *os.File) (*Entry, error) {
	return hashHoles(ctx, f, uploadHoles)
}

// HashKept is the same for a file in a kept folder.
func HashKept(ctx context.Context, f *os.File) (*Entry, error) { return hashHoles(ctx, f, 0) }

func hashHoles(ctx context.Context, f *os.File, least int64) (*Entry, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return nil, err
	}
	if holes, err := hasHoles(f, &st, least); err != nil || !holes {
		return nil, err
	}
	sum := sha256.New()
	n, _, err := saveParts(ctx, sum, f, st.Size)
	return &Entry{Size: n, SHA256: fmt.Sprintf("%x", sum.Sum(nil)), Holes: true}, err
}

// readParts checks a file that was saved as parts and gives each to data. It
// returns the size of the file.
func readParts(src io.Reader, data func(at int64, part io.Reader) error) (size int64, err error) {
	var head [partHead]byte
	for {
		if _, err = io.ReadFull(src, head[:]); err != nil {
			return 0, errors.Join(errHoles, err)
		}
		at, n := binary.BigEndian.Uint64(head[:]), binary.BigEndian.Uint64(head[8:])
		if at < uint64(size) || at > math.MaxInt64 || n > math.MaxInt64-at {
			return 0, errHoles
		}
		if n == 0 {
			if more, err := io.Copy(io.Discard, src); err != nil || more > 0 {
				return 0, errors.Join(errHoles, err)
			}
			return int64(at), nil
		}
		part := io.LimitReader(src, int64(n))
		if err = data(int64(at), part); err != nil {
			return 0, err
		}
		if part.(*io.LimitedReader).N != 0 {
			return 0, errors.Join(errHoles, io.ErrUnexpectedEOF)
		}
		size = int64(at + n)
	}
}

func checkParts(src io.Reader) error {
	_, err := readParts(src, func(_ int64, part io.Reader) error {
		_, err := io.Copy(io.Discard, part)
		return err
	})
	return err
}

// Restore writes the content of a file that Unpack put into src to an empty dst.
// What was a hole is one again.
func (e Entry) Restore(dst, src *os.File) error {
	if !e.Holes {
		_, err := io.Copy(dst, src)
		return err
	}
	size, err := readParts(src, func(at int64, part io.Reader) error {
		_, err := io.Copy(io.NewOffsetWriter(dst, at), part)
		return err
	})
	if err != nil {
		return err
	}
	return dst.Truncate(size)
}

// mayHaveHoles reports a member that a site wrote.
func mayHaveHoles(name string) bool {
	parts := strings.SplitN(name, "/", 4)
	return len(parts) == 4 && parts[0] == "sites" && (parts[2] == "kept" || parts[2] == "uploads")
}
