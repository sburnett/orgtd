package ui

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sburnett/orgtd/internal/org"
	"github.com/sburnett/orgtd/internal/workspace"
)

// editFile runs ":edit <file>" (":e"), vim's "open this file": the
// cursor goes to the file's header row — in :reference for a file in
// reference/, in :outline for any other. If the file isn't loaded yet it
// is first added to the workspace: loaded from disk if something outside
// orgtd created it, or else as a new, empty file that exists only in
// memory until ":w" — like vim, nothing touches disk until it's saved,
// and a new file left unedited is never written, nor kept: once the cursor
// leaves it, it's dropped again (see dropUntouchedNewFiles), so a mistyped
// name leaves nothing behind. arg is relative to the org
// directory — "notes", "notes.org" and "reference/wifi" are all fine; the
// ".org" extension is added if missing, and nothing outside the org
// directory and its reference/ subdirectory is accepted, since no other
// directory is ever scanned (see workspace.Load).
//
// The calendar and meeting-tags files have no header row in the views
// that show them, so for those it just opens that view.
func (m *Model) editFile(arg string) {
	if arg == "" {
		m.message = "Usage: :edit <file> — e.g. :e notes, or :e reference/wifi"
		return
	}
	rel, err := editTarget(arg)
	if err != nil {
		m.message = err.Error()
		return
	}
	if workspace.Ignored(filepath.Base(rel), m.cfg.OutlineIgnoreFiles) {
		m.message = rel + " is ignored by outline_ignore_files"
		return
	}
	path := filepath.Join(m.ws.Dir, rel)

	origin, _ := m.jumpEntryAt(m.cursor)
	f := m.loadedFile(path)
	created := false
	if f == nil {
		f, created, err = m.addFile(path)
		if err != nil {
			m.message = err.Error()
			return
		}
	}

	switch {
	case m.isNamedFile(f, m.cfg.CalendarFile):
		m.openView(calendarView)
	case m.isNamedFile(f, m.cfg.MeetingTagsFile):
		m.openView(meetingTagsView)
	case m.ws.IsReference(f):
		m.switchToView(referenceView)
		m.focusFile(f)
	default:
		m.switchToView(outlineView)
		m.focusFile(f)
	}
	if created {
		m.markOpenedNew(f)
		// Undoable: u takes the file away again. Its save point counts
		// this step, so the file still reads as unchanged.
		m.history.push(&newFileAction{f: f, origin: origin, view: m.view})
		m.history.markSaved(f)
		m.recomputeDirty()
		m.message = fmt.Sprintf("%q [New]", rel)
	}
}

func (m *Model) markOpenedNew(f *org.File) {
	if m.openedNew == nil {
		m.openedNew = make(map[*org.File]bool)
	}
	m.openedNew[f] = true
}

// newFileAction is ":edit" creating a new file (see editFile), as an
// undo step: reverting takes the file out of the workspace and puts the
// cursor back where ":edit" was typed; applying it again (redo) brings
// the file back, cursor on its header row. By the time it's undone, every
// later step on the file has been, so the file is empty again. It leaves
// the history when the file is saved (see Model.markSaved) or dropped
// (see dropUntouchedNewFiles), or reloaded by ":e!".
type newFileAction struct {
	f      *org.File
	origin jumpEntry // where ":edit" was typed
	view   viewKind  // the view ":edit" opened the file in
}

func (a *newFileAction) apply(m *Model) *org.Headline {
	if m.loadedFile(filepath.Clean(a.f.Path)) != nil {
		// Loaded meanwhile from disk (a :run command made it, say):
		// that copy is the file now, so don't add a second one.
		return nil
	}
	m.ws.Files = append(m.ws.Files, a.f)
	sort.Slice(m.ws.Files, func(i, j int) bool { return m.ws.Files[i].Path < m.ws.Files[j].Path })
	m.markOpenedNew(a.f)
	m.invalidateMeetingIndex()
	return nil
}

func (a *newFileAction) revert(m *Model) *org.Headline {
	m.ws.Files = slices.DeleteFunc(m.ws.Files, func(g *org.File) bool { return g == a.f })
	delete(m.openedNew, a.f)
	m.forgetJumpsToFile(a.f)
	m.invalidateMeetingIndex()
	return nil
}

func (a *newFileAction) focus(m *Model, applied bool) {
	if applied {
		if m.view != a.view {
			m.switchToViewNoJump(a.view)
		}
		m.focusFile(a.f)
		return
	}
	m.restoreJumpEntry(a.origin)
}

func (a *newFileAction) file() *org.File           { return a.f }
func (a *newFileAction) affected() []*org.Headline { return nil }

// newFileActionFor returns the step that created f, if it's in the
// history.
func (m *Model) newFileActionFor(f *org.File) *newFileAction {
	var found *newFileAction
	m.history.some(func(a undoAction) bool {
		if na, ok := a.(*newFileAction); ok && na.f == f {
			found = na
			return true
		}
		return false
	})
	return found
}

// forgetJumpsToFile removes f from every window's jump list (see
// window.forgetJumpsTo).
func (m *Model) forgetJumpsToFile(f *org.File) {
	m.window.forgetJumpsTo(f)
	for _, p := range m.panes() {
		if p.leaf != m.activeWin {
			p.leaf.win.forgetJumpsTo(f)
		}
	}
}

// dropUntouchedNewFiles takes out of the workspace every file ":edit"
// created that is still as it was opened — not saved, no entries, no
// preamble, and nothing but its creation in the undo history, applied
// or undone — once no
// window's cursor is on its header row. So ":e" with a mistyped name
// leaves nothing in the outline once you move on, nor in any jump list
// (see forgetJumpsTo). It runs after every
// update, but only in normal mode: insert mode and prompts may be in the
// middle of adding the file's first entry.
func (m *Model) dropUntouchedNewFiles() {
	if len(m.openedNew) == 0 || m.mode != normalMode {
		return
	}
	var dropped bool
	for f := range m.openedNew {
		if !f.New || m.loadedFile(f.Path) != f {
			delete(m.openedNew, f) // saved, or replaced by a reload
			continue
		}
		if len(f.Headlines) > 0 || len(f.Preamble) > 0 || m.hasEditsTo(f) || m.windowOnFile(f) {
			continue
		}
		m.ws.Files = slices.DeleteFunc(m.ws.Files, func(g *org.File) bool { return g == f })
		m.clearRefsForFile(f) // its creation step too
		m.forgetJumpsToFile(f)
		delete(m.openedNew, f)
		dropped = true
	}
	if dropped {
		m.invalidateMeetingIndex()
		m.rebuildKeepingCursor()
	}
}

// hasEditsTo reports whether any step in the undo history, applied or
// available to redo, is on f, other than its creation.
func (m *Model) hasEditsTo(f *org.File) bool {
	return m.history.some(func(a undoAction) bool {
		_, created := a.(*newFileAction)
		return a.file() == f && !created
	})
}

// windowOnFile reports whether any window's cursor is on f's header row.
func (m *Model) windowOnFile(f *org.File) bool {
	onFile := func(w *window) bool {
		return w.cursor >= 0 && w.cursor < len(w.rows) && w.rows[w.cursor].file == f
	}
	if onFile(&m.window) {
		return true
	}
	for _, p := range m.panes() {
		if p.leaf != m.activeWin && onFile(&p.leaf.win) {
			return true
		}
	}
	return false
}

// reloadFile runs ":e!": reload a file from the main branch (see
// reloadFromMain), throwing away its in-memory state — unsaved edits,
// undo history, marks — e.g. to take the branch's side of a conflict. arg names the file the way ":edit" does; empty means
// the file under the cursor.
func (m *Model) reloadFile(arg string) {
	var f *org.File
	if arg == "" {
		f = m.currentRowFile()
		if f == nil {
			m.message = "Usage: :e! [file] — reload a file from disk, discarding its unsaved changes"
			return
		}
	} else {
		rel, err := editTarget(arg)
		if err != nil {
			m.message = err.Error()
			return
		}
		if f = m.loadedFile(filepath.Join(m.ws.Dir, rel)); f == nil {
			m.message = rel + " isn't loaded — :e " + arg + " opens it"
			return
		}
	}
	name := filepath.Base(f.Path)
	if m.fileHasImmutableHeadline(f) {
		m.message = name + " has entries being formatted by :format-links; can't reload it yet"
		return
	}
	newFile, err := m.reloadFromMain(f)
	if err != nil {
		m.message = fmt.Sprintf("Could not reload %s: %v", name, err)
		return
	}
	if m.openedNew[f] {
		// Still unsaved, so emptied again: droppable once more.
		m.openedNew[newFile] = true
	}
	m.rebuildRows()
	m.focusFile(newFile)
	m.recomputeDirty()
	m.message = "Reloaded " + name + " from " + m.cfg.MainBranch
}

// swapFile replaces the loaded file old with newFile (freshly parsed from
// disk), dropping everything that referred to old's headlines: undo
// history, marks, the review target and dirty markers. The caller rebuilds
// the rows.
func (m *Model) swapFile(old, newFile *org.File) {
	for i, wf := range m.ws.Files {
		if wf == old {
			m.ws.Files[i] = newFile
			break
		}
	}
	m.clearRefsForFile(old)
}

// editTarget turns :edit's argument into a path relative to the org
// directory — "name.org" or "reference/name.org" — or an error whose text
// is the message to show.
func editTarget(arg string) (string, error) {
	parts := strings.Split(arg, "/")
	inReference := len(parts) == 2 && parts[0] == workspace.ReferenceDir
	if inReference {
		parts = parts[1:]
	}
	if len(parts) != 1 {
		return "", fmt.Errorf("Only files in the org directory or %s/ can be edited", workspace.ReferenceDir)
	}
	name := parts[0]
	if name == "" || strings.HasPrefix(name, ".") || strings.Contains(name, `\`) {
		return "", fmt.Errorf("Invalid file name %q", name)
	}
	if filepath.Ext(name) != ".org" {
		name += ".org"
	}
	if inReference {
		return workspace.ReferenceDir + "/" + name, nil
	}
	return name, nil
}

// loadedFile returns the workspace file at path, or nil.
func (m *Model) loadedFile(path string) *org.File {
	for _, f := range m.ws.Files {
		if filepath.Clean(f.Path) == path {
			return f
		}
	}
	return nil
}

// addFile adds the file at path to the workspace: parsed from disk if it's
// there (created outside orgtd), otherwise a new, empty file held only in
// memory — nothing is written, not even its directory, until ":w" saves
// an edit to it (see org.File.New). created reports which.
func (m *Model) addFile(path string) (f *org.File, created bool, err error) {
	f, err = org.ParseFile(path, m.kw)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		f, created = &org.File{Path: path, New: true}, true
	case err != nil:
		return nil, false, fmt.Errorf("Loading %s: %v", filepath.Base(path), err)
	}
	m.ws.Files = append(m.ws.Files, f)
	sort.Slice(m.ws.Files, func(i, j int) bool { return m.ws.Files[i].Path < m.ws.Files[j].Path })
	return f, created, nil
}

// completeEditArg lists the ":edit" arguments starting with partial: the
// ".org" files directly in the org directory, "reference/" itself, and the
// files in it — each whether already loaded or only on disk (so a file
// created from a shell can be found without knowing its name by heart).
func (m *Model) completeEditArg(partial string) []string {
	seen := map[string]bool{workspace.ReferenceDir + "/": true}
	for _, dir := range []string{"", workspace.ReferenceDir} {
		entries, _ := os.ReadDir(filepath.Join(m.ws.Dir, dir))
		for _, e := range entries {
			if !e.IsDir() && filepath.Ext(e.Name()) == ".org" && !strings.HasPrefix(e.Name(), ".") {
				seen[filepath.Join(dir, e.Name())] = true
			}
		}
	}
	for _, f := range m.ws.Files {
		if rel, err := filepath.Rel(m.ws.Dir, f.Path); err == nil {
			seen[filepath.ToSlash(rel)] = true
		}
	}

	var matches []string
	for cand := range seen {
		if strings.HasPrefix(cand, partial) && !workspace.Ignored(filepath.Base(cand), m.cfg.OutlineIgnoreFiles) {
			matches = append(matches, cand)
		}
	}
	return matches
}
