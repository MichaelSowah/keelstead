// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"path"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/site"
	"github.com/keelstead/keelstead/internal/tree"
)

// Plan is what becomes of an archive, decided before anything is written. Its
// names are those in the project.
type Plan struct {
	Files, Folders, Links []Item
	Bytes                 int64
	// LeftOut names what stays behind: a whole folder once, not what is in it.
	LeftOut []string
	// Package is the folder that was around everything, see Options.Package.
	Package string
	kinds   map[string]byte
	// small has every name of a folder in small letters, while the plan is made.
	small map[place]bool
}

// AnyPackage is for the ZIP of a developer, whose folder nobody knows before. What
// a Mac adds to it stays behind.
const AnyPackage = "*"

type place struct{ folder, name string }

type Item struct {
	Name, Target string
	Executable   bool
	Size         int64
	place        int
}

// Has reports a file or a link, HasFolder a folder.
func (p Plan) Has(name string) bool       { k, ok := p.kinds[name]; return ok && k != kindFolder }
func (p Plan) HasFolder(name string) bool { return p.kinds[name] == kindFolder }

// Entries counts files, folders and links.
func (p Plan) Entries() int { return len(p.Files) + len(p.Folders) + len(p.Links) }

type named struct {
	entry
	place int
}

// plan applies every rule for names to the list of the helper.
func plan(all []entry, o Options) (Plan, error) {
	kept := make([]named, 0, len(all))
	for i, e := range all {
		name := e.name
		if e.kind == kindFolder {
			name = strings.TrimSuffix(name, "/")
		}
		for strings.HasPrefix(name, "./") {
			name = name[2:]
		}
		if (name == "" || name == ".") && e.kind == kindFolder {
			continue
		}
		if !safe(name) {
			return Plan{}, refuse(UnsafeName, e.name)
		}
		switch {
		case e.kind != kindFile && e.kind != kindFolder && e.kind != kindLink:
			return Plan{}, refuse(Special, e.name)
		case (o.Package == "" || o.Package == AnyPackage) && unwanted(name):
			continue
		}
		e.name = name
		kept = append(kept, named{e, i})
	}
	if o.Package == AnyPackage {
		if len(kept) == 0 {
			return Plan{}, refuse(NoFiles, "")
		}
		o.Package, _, _ = strings.Cut(kept[0].name, "/")
	}
	var err error
	if o.Package == "" {
		kept, err = inFolder(withoutTop(kept), o.Folder)
	} else {
		kept, err = inPackage(kept, o.Package)
	}
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Package: o.Package, kinds: map[string]byte{}, small: map[place]bool{}}
	composer, gone := map[string]bool{}, map[string]bool{}
	for _, n := range kept {
		if path.Base(n.name) == "composer.json" {
			composer[path.Dir(n.name)] = true
		}
	}
	kept = slices.DeleteFunc(kept, func(n named) bool {
		if o.Package != "" {
			return false
		}
		out := leftOut(n.name, composer, o)
		if out != "" && !gone[out] {
			gone[out] = true
			p.LeftOut = append(p.LeftOut, out)
		}
		return out != ""
	})
	// Nothing is built for more entries than a version can have. Folders that
	// only a name mentions count while they are added.
	if len(kept) > tree.MaxFiles {
		return Plan{}, tooMany()
	}
	if err = p.add(kept); err != nil {
		return Plan{}, err
	}
	if len(p.Files) == 0 {
		return Plan{}, refuse(NoFiles, "")
	}
	for _, name := range o.Writable {
		if err = p.folder(name, name, FolderBlocked); err != nil {
			return Plan{}, err
		}
	}
	if err = p.links(); err != nil {
		return Plan{}, err
	}
	p.small = nil
	return p, nil
}

// tooMany says one more than allowed: nobody counts further.
func tooMany() error { return large(Files, tree.MaxFiles+1, tree.MaxFiles) }

// safe is the rule for every name in the archive, also of what is left out. The
// names that stay follow tree.ValidName as well.
func safe(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || tree.SafePath(part) != nil {
			return false
		}
	}
	return len(name) <= 1024
}

func unwanted(name string) bool {
	return name == "__MACOSX" || strings.HasPrefix(name, "__MACOSX/") || path.Base(name) == ".DS_Store"
}

// withoutTop removes the one folder around everything, as in the archives of
// GitHub.
func withoutTop(all []named) []named {
	if len(all) == 0 {
		return all
	}
	top, _, _ := strings.Cut(all[0].name, "/")
	for _, n := range all {
		first, _, below := strings.Cut(n.name, "/")
		if first != top || !below && n.kind != kindFolder {
			return all
		}
	}
	return below(all, top)
}

// below keeps what is in the folder, in the same memory.
func below(all []named, folder string) []named {
	out := all[:0]
	for _, n := range all {
		if name, ok := strings.CutPrefix(n.name, folder+"/"); ok {
			n.name = name
			out = append(out, n)
		}
	}
	return out
}

func inFolder(all []named, folder string) ([]named, error) {
	if folder == "" || len(all) == 0 {
		return all, nil
	}
	if all = below(all, folder); len(all) == 0 {
		return nil, refuse(NoProject, folder)
	}
	return all, nil
}

// inPackage refuses anything beside the folder of a package.
func inPackage(all []named, folder string) ([]named, error) {
	if folder == "." {
		return all, nil
	}
	for _, n := range all {
		if first, _, below := strings.Cut(n.name, "/"); first != folder || !below && n.kind != kindFolder {
			return nil, refuse(NoProject, n.name)
		}
	}
	return below(all, folder), nil
}

// leftOut returns what of this name stays behind: the entry itself or a folder
// above it.
func leftOut(name string, composer map[string]bool, o Options) string {
	at := 0
	packages := strings.HasPrefix(name, site.PackagesFolder+"/")
	for part := range strings.SplitSeq(name, "/") {
		end := at + len(part)
		whole, small := name[:end], strings.ToLower(part)
		switch {
		case small == ".git", small == "node_modules" && !o.Modules,
			o.Environments && !packages && (small == ".venv" || small == "venv" || small == "__pycache__"):
			return whole
		case end == len(name) && secretName(whole, small, composer):
			return whole
		}
		at = end + 1
	}
	return ""
}

// secretName finds files that hold a secret by their name. Private keys with
// other names are found by what is in them.
func secretName(name, base string, composer map[string]bool) bool {
	switch base {
	case ".env.example":
		return false
	case ".env", ".npmrc", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519":
		return true
	case "auth.json":
		// Composer reads it beside composer.json. A file of this name somewhere
		// else can be a translation.
		dir := path.Dir(name)
		return dir == "." || composer[dir]
	}
	return strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".ppk") || strings.HasSuffix(base, ".pfx") || strings.HasSuffix(base, ".p12")
}

// add takes the entries with every folder above them.
func (p *Plan) add(all []named) error {
	listed := map[string]bool{}
	for _, n := range all {
		if levels := 1 + strings.Count(n.name, "/"); levels > tree.MaxDepth {
			return large(Levels, int64(levels), tree.MaxDepth)
		}
		if tree.ValidName(n.name) != nil {
			return refuse(UnsafeName, n.name)
		}
		if listed[n.name] {
			return refuse(Twice, n.name)
		}
		listed[n.name] = true
		if n.kind == kindFolder {
			if err := p.folder(n.name, n.name, FileAndFolder); err != nil {
				return err
			}
			continue
		}
		if dir := path.Dir(n.name); dir != "." {
			if err := p.folder(dir, n.name, FileAndFolder); err != nil {
				return err
			}
		}
		if p.kinds[n.name] != 0 {
			return refuse(FileAndFolder, n.name)
		}
		if err := p.name(n.name, n.name, n.kind); err != nil {
			return err
		}
		item := Item{Name: n.name, Target: n.target, Executable: n.executable, Size: n.size, place: n.place}
		if n.kind == kindLink {
			p.Links = append(p.Links, item)
			continue
		}
		p.Files = append(p.Files, item)
		// Compare first, so that no declared size can overflow the sum.
		if n.size > tree.MaxBytes || p.Bytes+n.size > tree.MaxBytes {
			return large(UnpackedBytes, max(p.Bytes, 0)+min(n.size, 1<<50), tree.MaxBytes)
		}
		p.Bytes += n.size
	}
	return nil
}

// name takes one more name, if there is room for it and no other in the same
// folder differs only in capital letters. The entry is what the archive calls it.
func (p *Plan) name(name, entry string, kind byte) error {
	if p.Entries() == tree.MaxFiles {
		return tooMany()
	}
	at := place{path.Dir(name), strings.ToLower(path.Base(name))}
	if p.small[at] {
		return refuse(Capitals, entry)
	}
	p.small[at], p.kinds[name] = true, kind
	return nil
}

// folder adds a folder and those above it.
func (p *Plan) folder(name, entry, reason string) error {
	switch p.kinds[name] {
	case kindFolder:
		return nil
	case 0:
	default:
		return refuse(reason, name)
	}
	if dir := path.Dir(name); dir != "." {
		if err := p.folder(dir, entry, reason); err != nil {
			return err
		}
	}
	if err := p.name(name, entry, kindFolder); err != nil {
		return err
	}
	p.Folders = append(p.Folders, Item{Name: name})
	return nil
}

// links brings targets into the one form that the store accepts, and refuses
// those that lead out.
func (p *Plan) links() error {
	entries := make([]tree.Entry, len(p.Links))
	for i := range p.Links {
		l := &p.Links[i]
		target := strings.TrimSuffix(l.Target, "/")
		for strings.HasPrefix(target, "./") {
			target = target[2:]
		}
		l.Target = target
		entries[i] = tree.Entry{Path: l.Name, Kind: tree.Link, Target: target}
	}
	if name := tree.BadLink(entries); name != "" {
		return refuse(LinkOutside, name)
	}
	return nil
}
