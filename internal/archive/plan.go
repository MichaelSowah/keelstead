// Copyright (c) 2026 Michael Tawiah Sowah and Keelstead contributors
// SPDX-License-Identifier: AGPL-3.0-only

package archive

import (
	"path"
	"slices"
	"strings"

	"github.com/keelstead/keelstead/internal/tree"
)

// Plan is what becomes of an archive, decided before anything is written. Its
// names are those in the project.
type Plan struct {
	Files, Folders, Links []Item
	Bytes                 int64
	// LeftOut names what stays behind: a whole folder once, not what is in it.
	LeftOut []string
	kinds   map[string]byte
}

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
func plan(all []entry, folder string, writable []string) (Plan, error) {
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
		case e.size < 0:
			return Plan{}, refuse(WrongSize, e.name)
		case unwanted(name):
			continue
		}
		e.name = name
		kept = append(kept, named{e, i})
	}
	kept, err := inFolder(withoutTop(kept), folder)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{kinds: map[string]byte{}}
	names, gone := map[string]bool{}, map[string]bool{}
	for _, n := range kept {
		names[n.name] = true
	}
	kept = slices.DeleteFunc(kept, func(n named) bool {
		out := leftOut(n.name, names)
		if out != "" && !gone[out] {
			gone[out] = true
			p.LeftOut = append(p.LeftOut, out)
		}
		return out != ""
	})
	if err = p.add(kept); err != nil {
		return Plan{}, err
	}
	if len(p.Files) == 0 {
		return Plan{}, refuse(NoFiles, "")
	}
	for _, name := range writable {
		if err = p.folder(name, FolderBlocked); err != nil {
			return Plan{}, err
		}
	}
	if err = p.links(); err != nil {
		return Plan{}, err
	}
	if n := p.Entries(); n > tree.MaxFiles {
		return Plan{}, large(Files, int64(n), tree.MaxFiles)
	}
	return p, nil
}

// safe is the rule for every name in the archive, also of what is left out.
// The package tree checks the final names again.
func safe(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || tree.ValidName(part) != nil {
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

func below(all []named, folder string) (out []named) {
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

// leftOut returns what of this name stays behind: the entry itself or a folder
// above it.
func leftOut(name string, all map[string]bool) string {
	at := 0
	for part := range strings.SplitSeq(name, "/") {
		end := at + len(part)
		whole, small := name[:end], strings.ToLower(part)
		switch {
		case small == ".git", small == "node_modules":
			return whole
		case end == len(name) && secretName(whole, small, all):
			return whole
		}
		at = end + 1
	}
	return ""
}

// secretName finds files that hold a secret by their name. Private keys with
// other names are found by what is in them.
func secretName(name, base string, all map[string]bool) bool {
	switch base {
	case ".env.example":
		return false
	case ".env", ".npmrc", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519":
		return true
	case "auth.json":
		// Composer reads it beside composer.json. A file of this name somewhere
		// else can be a translation.
		dir := path.Dir(name)
		return dir == "." || all[path.Join(dir, "composer.json")]
	}
	return strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".ppk") || strings.HasSuffix(base, ".pfx") || strings.HasSuffix(base, ".p12")
}

// add takes the entries with every folder above them.
func (p *Plan) add(all []named) error {
	small := map[string]string{}
	listed := map[string]bool{}
	for _, n := range all {
		if levels := 1 + strings.Count(n.name, "/"); levels > tree.MaxDepth {
			return large(Levels, int64(levels), tree.MaxDepth)
		}
		if listed[n.name] {
			return refuse(Twice, n.name)
		}
		listed[n.name] = true
		for i := 0; i <= len(n.name); i++ {
			if i < len(n.name) && n.name[i] != '/' {
				continue
			}
			part := n.name[:i]
			key := strings.ToLower(part)
			if other, ok := small[key]; ok && other != part {
				return refuse(Capitals, n.name)
			}
			small[key] = part
		}
		if dir := path.Dir(n.name); dir != "." {
			if err := p.folder(dir, FileAndFolder); err != nil {
				return err
			}
		}
		if n.kind == kindFolder {
			if err := p.folder(n.name, FileAndFolder); err != nil {
				return err
			}
			continue
		}
		if p.kinds[n.name] != 0 {
			return refuse(FileAndFolder, n.name)
		}
		p.kinds[n.name] = n.kind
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

// folder adds a folder and those above it.
func (p *Plan) folder(name, reason string) error {
	switch p.kinds[name] {
	case kindFolder:
		return nil
	case 0:
	default:
		return refuse(reason, name)
	}
	if dir := path.Dir(name); dir != "." {
		if err := p.folder(dir, reason); err != nil {
			return err
		}
	}
	p.kinds[name] = kindFolder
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
