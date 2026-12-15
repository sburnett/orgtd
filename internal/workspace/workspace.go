// Package workspace loads a directory of org files into memory. It does
// not watch the directory for changes or write files itself: the UI
// mutates the loaded trees and saves them through internal/gitstore on
// :w. See DESIGN.md §3.
package workspace

import (
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sburnett/orgtd/internal/org"
)

// Workspace holds every org file found in a directory tree (see Load).
type Workspace struct {
	Dir   string
	Files []*org.File // sorted by Path
}

// Filter decides which paths under the workspace directory are org files
// orgtd loads and manages: every *.org file at any depth, except one
// whose base name matches an Ignore glob (outline_ignore_files), one
// inside a dot-directory (.git, say), and one inside a Skip directory.
// Dotfiles themselves (.calendar.org) are included: they're loaded, just
// left out of the folder views. gitstore uses the same Filter, so what's
// loaded and what a save commits always agree.
type Filter struct {
	Ignore []string // globs matched against a file's base name
	Skip   []string // slash-separated directories, relative to the workspace directory, never scanned (the scratch directory)
}

// NewFilter returns the Filter for the workspace directory dir: ignore is
// outline_ignore_files, and skip lists absolute directories never to
// scan, of which only those inside dir matter (the scratch directory,
// when it lives there).
func NewFilter(dir string, ignore []string, skip ...string) Filter {
	f := Filter{Ignore: ignore}
	for _, s := range skip {
		rel, err := filepath.Rel(dir, s)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		f.Skip = append(f.Skip, filepath.ToSlash(rel))
	}
	return f
}

// Check reports an error for a malformed Ignore glob.
func (f Filter) Check() error {
	for _, pattern := range f.Ignore {
		if _, err := filepath.Match(pattern, ""); err != nil {
			return fmt.Errorf("workspace: ignore pattern %q: %w", pattern, err)
		}
	}
	return nil
}

// ScansDir reports whether the directory rel (slash-separated, relative
// to the workspace directory; "." or "" is the directory itself) is
// scanned for org files: it isn't, and nor is anything under it, if any
// of its components starts with "." or it's under a Skip directory.
func (f Filter) ScansDir(rel string) bool {
	rel = path.Clean(rel)
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, "../") || path.IsAbs(rel) {
		return false
	}
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	for _, s := range f.Skip {
		if rel == s || strings.HasPrefix(rel, s+"/") {
			return false
		}
	}
	return true
}

// Includes reports whether rel (slash-separated, relative to the
// workspace directory) is an org file orgtd loads and manages.
func (f Filter) Includes(rel string) bool {
	dir, name := path.Split(rel)
	if path.Ext(name) != ".org" || strings.HasPrefix(name, ".#") || Ignored(name, f.Ignore) {
		return false // .#name.org: an Emacs lock file
	}
	return f.ScansDir(dir)
}

// Load discovers the *.org files under dir that filter includes, at any
// depth (see Filter), and parses each of them with kw's keywords. A file
// an ignore glob matches is skipped without being read; a malformed glob
// is an error. Symbolic links to directories aren't followed.
func Load(dir string, kw org.Keywords, filter Filter) (*Workspace, error) {
	if err := filter.Check(); err != nil {
		return nil, err
	}
	paths, err := OrgPaths(dir, filter)
	if err != nil {
		return nil, err
	}
	ws := &Workspace{Dir: dir}
	for _, p := range paths {
		f, err := org.ParseFile(p, kw)
		if err != nil {
			return nil, err
		}
		ws.Files = append(ws.Files, f)
	}
	return ws, nil
}

// OrgPaths lists, sorted, every file under dir that filter includes —
// symbolic links among them, which aren't followed into directories but
// are listed like files.
func OrgPaths(dir string, filter Filter) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return fmt.Errorf("workspace: reading %s: %w", dir, err)
			}
			return nil // an unreadable subdirectory is skipped
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if !filter.ScansDir(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if filter.Includes(rel) { // a symbolic link to a file too
			paths = append(paths, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	return paths, nil
}

// Ignored reports whether the base name name matches one of the globs in
// patterns (filepath.Match syntax).
func Ignored(name string, patterns []string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		ok, _ := filepath.Match(pattern, name)
		return ok
	})
}

// Rel returns f's path relative to the workspace directory,
// slash-separated ("notes.org", "projects/house.org").
func (w *Workspace) Rel(f *org.File) string {
	rel, err := filepath.Rel(w.Dir, f.Path)
	if err != nil {
		return filepath.ToSlash(f.Path)
	}
	return filepath.ToSlash(rel)
}

// IsNamed reports whether f is the file directly in the workspace
// directory whose base name is name — how a configured special file
// (inbox, calendar, meeting-tags) is found. A file of the same name in a
// subdirectory is an ordinary file, not that one.
func (w *Workspace) IsNamed(f *org.File, name string) bool {
	return w.Rel(f) == name
}

// FileOf returns the loaded file that h's tree belongs to — found by
// walking up to h's root headline and looking for it among each file's
// top-level headlines — or nil if it isn't in any loaded file (e.g. an
// external edit replaced it out from under a stale reference).
func (w *Workspace) FileOf(h *org.Headline) *org.File {
	root := h
	for root.Parent != nil {
		root = root.Parent
	}
	for _, f := range w.Files {
		for _, top := range f.Headlines {
			if top == root {
				return f
			}
		}
	}
	return nil
}

// Locate returns the file, parent (nil if top-level) and index of h within
// its parent's children (or its file's top-level list). f can come back
// nil if h's root isn't in any loaded file — index is -1 in that case too
// when h is top-level, since there's nowhere to look it up; a nested h
// whose parent still lists it is found regardless of f.
func (w *Workspace) Locate(h *org.Headline) (f *org.File, parent *org.Headline, index int) {
	f = w.FileOf(h)
	parent = h.Parent
	return f, parent, org.Siblings{File: f, Parent: parent}.IndexOf(h)
}
