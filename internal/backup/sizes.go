// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package backup

import (
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// ErrKeptMany stops a backup, because nobody knows which files matter.
var ErrKeptMany = fmt.Errorf("the kept folders of one backup can have %d files and folders, or fewer with very long names; leave out a subfolder that can be made again", keptEntries)

// Blame is a refusal of a backup because of what one site has written into a
// kept folder or its uploads. Without that site there is a backup.
type Blame struct {
	SiteID, Site string
	Folder       string // Empty for uploads.
	Files        int
	Bytes        int64
	Err          error
}

func (b *Blame) Error() string {
	what := "its uploads have"
	if b.Folder != "" {
		what = "the kept folder " + b.Folder + " has"
	}
	return fmt.Sprintf("%s: %s the most, %d files and folders with %d MiB: %v", b.Site, what, b.Files, b.Bytes>>20, b.Err)
}
func (b *Blame) Unwrap() error { return b.Err }

type size struct {
	files, text int
	bytes       int64
}

func (s *size) add(files, text int, bytes int64) {
	s.files, s.text, s.bytes = s.files+files, s.text+text, s.bytes+bytes
}

func (s size) many() bool { return s.files > keptEntries || s.text > keptText }

// share weighs the number of files and the space of their names.
func (s size) share() int64 { return int64(max(s.files*(keptText/keptEntries), s.text)) }

// Sizes is what the sites have written into the kept folders and uploads of one
// archive.
type Sizes struct {
	// Largest is the largest file.
	Largest int64
	kept    size
	all     size
	sites   []*siteSize
}

type siteSize struct {
	id string
	size
	folders []*folderSize
}

type folderSize struct {
	path string
	size
}

// of finds a kept folder of a site, or without a path its uploads.
func (s *Sizes) of(id, folder string) (*siteSize, *folderSize) {
	var site *siteSize
	for _, x := range s.sites {
		if x.id == id {
			site = x
		}
	}
	if site == nil {
		site = &siteSize{id: id}
		s.sites = append(s.sites, site)
	}
	for _, f := range site.folders {
		if f.path == folder {
			return site, f
		}
	}
	f := &folderSize{path: folder}
	site.folders = append(site.folders, f)
	return site, f
}

func (s *Sizes) add(id, folder string, files, text int, bytes int64) *siteSize {
	site, f := s.of(id, folder)
	for _, x := range []*size{&s.all, &site.size, &f.size} {
		x.add(files, text, bytes)
	}
	if folder != "" {
		s.kept.add(files, text, bytes)
	}
	s.Largest = max(s.Largest, bytes)
	return site
}

func (s *Sizes) Bytes() int64 { return s.all.bytes }

// Check refuses more than the kept folders of one archive can have.
func (s *Sizes) Check() error {
	if s.kept.many() {
		return s.Blame(ErrKeptMany)
	}
	return nil
}

// Blame names the site that has the most, and its largest folder, if err comes
// from the amount. The site that the backup has just reached may have done
// nothing.
func (s *Sizes) Blame(err error) error {
	var known *Blame
	var by func(size) int64
	switch {
	case errors.As(err, &known):
	case errors.Is(err, ErrKeptMany), errors.Is(err, errMany):
		by = size.share
	case errors.Is(err, ErrSpace) && !errors.Is(err, unix.EIO):
		by = func(x size) int64 { return x.bytes }
	}
	if by == nil {
		return err
	}
	var site *siteSize
	for _, x := range s.sites {
		if by(x.size) > 0 && (site == nil || by(x.size) > by(site.size)) {
			site = x
		}
	}
	if site == nil {
		return err
	}
	most := site.folders[0]
	for _, f := range site.folders {
		if by(f.size) > by(most.size) {
			most = f
		}
	}
	return &Blame{SiteID: site.id, Site: site.id, Folder: most.path, Files: most.files, Bytes: most.bytes, Err: err}
}
