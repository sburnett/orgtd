package ui

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sburnett/orgtd/internal/org"
)

// viewKind identifies a view: one way of listing the workspace's entries
// (or, for the read-only views, some other text) as m.rows. The behavior
// that differs per view lives in its viewSpec, in the viewSpecs table
// below — not in switches scattered around the package.
type viewKind int

const (
	// pathView shows one file, or the files directly in one folder, of
	// the org directory: whichever the window's scope names (see
	// editFile). It has no ":command" of its own — ":edit" opens it.
	pathView viewKind = iota
	agendaView
	configView
	logView
	helpView
	calendarView
	meetingTagsView
	tagsView
	snippetsView

	numViews // not a view: the number of views, sizing viewSpecs
)

// viewSpec describes everything that varies from one view to the next.
// Only build is required; every other field has a sensible default, noted
// on it.
//
// To add a view: add a viewKind constant above, give it an entry in
// viewSpecs (in init, below), and write its build function. Its
// ":command", status-line label, empty message, Tab completion and
// Enter behavior all come from the spec.
type viewSpec struct {
	// command is the ":" command that opens the view (":agenda", ...).
	command string

	// label is the view's name in the status line. Empty means the
	// file or folder pathView shows (see scopeLabel).
	label string

	// build appends the view's rows to dst. ignoreFold asks it to descend
	// into every fold as if everything were expanded, which search uses to
	// scan text the user can't currently see (see searchRows); it only
	// matters to views with folds.
	build func(m *Model, dst *[]row, ignoreFold bool)

	// folds reports whether the view's rows honor m.collapsed (and so can
	// hide matches search needs to find and reveal — see searchRows and
	// revealRow).
	folds bool

	// properties reports whether an unfolded entry shows its property
	// drawer (see showsProperties): in the outline's own views, where
	// entries are edited, but not in :calendar or :meeting-tags, whose
	// properties are machine-written.
	properties bool

	// empty is the message shown when the view has no rows. Nil means the
	// generic "No org files found."
	empty func(m *Model) string

	// enter is what Enter does on the cursor's row. Nil means nothing.
	enter func(m *Model)

	// open is what the view's ":command" does. Nil means switchToView —
	// views that need to prepare something first (review pins its
	// target, calendar lands on the current meeting, diff runs git) set
	// it.
	open func(m *Model)

	// rebuildOnResize is true for a view whose rows are pre-wrapped to the
	// terminal width when built (:help's glamour output), so a resize
	// while it's open needs a rebuild rather than just a new page size.
	rebuildOnResize bool

	// static is true for a view whose rows don't depend on the workspace
	// (:help, and :log, which only updates when reopened anyway), so an
	// inactive window showing it is left alone rather than rebuilt after
	// every key (see syncWindows) — :help's is costly to render.
	static bool
}

// viewSpecs is indexed by viewKind. Populated in init rather than as a
// var initializer because the functions it refers to reach rebuildRows,
// which reads viewSpecs — Go rejects that as an initialization cycle.
var viewSpecs [numViews]viewSpec

func init() {
	viewSpecs = [numViews]viewSpec{
		pathView: {
			build:      (*Model).appendPathRows,
			folds:      true,
			properties: true,
			empty: func(m *Model) string {
				return fmt.Sprintf("No org files in %s.", m.scopeLabel())
			},
		},
		agendaView: {
			command: "agenda",
			label:   "agenda",
			build:   flat((*Model).appendAgendaRows),
			empty: func(m *Model) string {
				return fmt.Sprintf("Nothing due in the next %d days. :e . to go back.", m.cfg.AgendaWindowDays)
			},
			enter: (*Model).jumpToSource,
		},
		calendarView: {
			command: "calendar",
			label:   "calendar",
			build:   (*Model).appendCalendarRows,
			folds:   true,
			empty:   func(*Model) string { return "No calendar events found. :e . to go back." },
			open:    (*Model).enterCalendarView,
			enter:   (*Model).jumpToLinkedSource,
		},
		meetingTagsView: {
			command: "meeting-tags",
			label:   "meeting-tags",
			build:   (*Model).appendMeetingTagsRows,
			folds:   true,
			empty:   func(*Model) string { return "No meeting tags yet. :e . to go back." },
		},
		tagsView: {
			command: "tags",
			label:   "tags",
			build:   flat((*Model).appendTagsRows),
			empty:   func(*Model) string { return "No tags found. :e . to go back." },
			enter:   (*Model).jumpToSource,
		},
		snippetsView: {
			command: "snippets",
			label:   "snippets",
			build:   flat((*Model).appendSnippetsRows),
			empty: func(m *Model) string {
				return fmt.Sprintf("Nothing completed in the last %d days. :e . to go back.", m.cfg.SnippetsWindowDays)
			},
			enter: (*Model).jumpToSnippetSource,
		},
		configView: {
			command: "config",
			label:   "config",
			build:   flat((*Model).appendConfigRows),
		},
		logView: {
			command: "log",
			label:   "log",
			build:   flat((*Model).appendLogRows),
			static:  true,
		},
		helpView: {
			command:         "help",
			label:           "help",
			build:           flat((*Model).appendHelpRows),
			rebuildOnResize: true,
			static:          true,
		},
	}
}

// flat adapts a row builder that has no folds to honor to viewSpec.build's
// signature.
func flat(f func(m *Model, dst *[]row)) func(m *Model, dst *[]row, ignoreFold bool) {
	return func(m *Model, dst *[]row, _ bool) { f(m, dst) }
}

// spec returns the viewSpec for the view currently showing.
func (m *Model) spec() *viewSpec {
	return &viewSpecs[m.view]
}

// viewForCommand returns the view whose ":command" is cmd, or nil if cmd
// isn't a view's command.
func viewForCommand(cmd string) (viewKind, *viewSpec) {
	for k := range viewSpecs {
		if cmd != "" && viewSpecs[k].command == cmd {
			return viewKind(k), &viewSpecs[k]
		}
	}
	return 0, nil
}

// openView runs a view's ":command": its own open hook, or a plain
// switchToView.
func (m *Model) openView(k viewKind) {
	if open := viewSpecs[k].open; open != nil {
		open(m)
		return
	}
	m.switchToView(k)
}

// appendPathRows appends pathView's rows: for each file the window's
// scope shows (see scopeShows), in path order, a file header row and
// then its foldable headlines. Used by pathView, and by search's fully
// expanded copy of it (ignoreFold).
//
// A single file shows without its header row, since the status line
// already names it, and with every entry one level further left (see
// indentShift) — unless none of its entries is visible (a new, empty
// file, say), when the header row is all there is to put the cursor on,
// for o/O to add the first entry.
func (m *Model) appendPathRows(dst *[]row, ignoreFold bool) {
	if f := m.scopeFile(); f != nil && slices.ContainsFunc(f.Headlines, func(h *org.Headline) bool { return !m.hiddenAsStaleDone(h) }) {
		m.headerless = true
		m.appendHeadlines(dst, f.Headlines, ignoreFold)
		return
	}
	m.headerless = false
	for _, f := range m.ws.Files {
		if !m.scopeShows(m.scope, f) {
			continue
		}
		*dst = append(*dst, row{kind: rowFile, file: f})
		m.appendHeadlines(dst, f.Headlines, ignoreFold)
	}
}

// scopeFile returns the file pathView's scope names, or nil if it names
// a folder (or the view isn't pathView).
func (m *Model) scopeFile() *org.File {
	scope := path.Clean(m.scope)
	if m.view != pathView || scope == "." {
		return nil
	}
	return m.loadedFile(filepath.Join(m.ws.Dir, filepath.FromSlash(scope)))
}

// indentShift is how many levels every outline row's indentation is
// reduced by: one in a single-file view, which has no file header row
// for top-level entries to sit under (see appendPathRows), else none.
func (m Model) indentShift() int {
	if m.headerless {
		return 1
	}
	return 0
}

// isSpecialFile reports whether f is the calendar file or the
// meeting-tags file, which have views of their own (:calendar,
// :meeting-tags) and are left out of the folder views and :snippets.
func (m *Model) isSpecialFile(f *org.File) bool {
	return m.isNamedFile(f, m.cfg.CalendarFile) || m.isNamedFile(f, m.cfg.MeetingTagsFile)
}

// hiddenInFolder reports whether a folder view leaves f out: a dotfile
// (".calendar.org"), or a special file (see isSpecialFile). ":edit" on
// the file itself still shows it.
func (m *Model) hiddenInFolder(f *org.File) bool {
	return strings.HasPrefix(filepath.Base(f.Path), ".") || m.isSpecialFile(f)
}

// scopeShows reports whether pathView with scope (a path relative to the
// org directory, slash-separated: "." or "" for the org directory
// itself, "projects" for a folder, "notes.org" for a file) lists f: f is
// that file, or lives directly in that folder and isn't hidden there
// (see hiddenInFolder).
func (m *Model) scopeShows(scope string, f *org.File) bool {
	scope = path.Clean(scope)
	rel := m.ws.Rel(f)
	if rel == scope {
		return true
	}
	return path.Dir(rel) == scope && !m.hiddenInFolder(f)
}

// homeScope is the scope pathView shows f in when it has to switch to
// show it (see showFileOf): f's folder, unless that hides f, in which
// case f on its own.
func (m *Model) homeScope(f *org.File) string {
	if m.hiddenInFolder(f) {
		return m.ws.Rel(f)
	}
	return path.Dir(m.ws.Rel(f))
}

// scopeLabel is how the status line names what pathView shows: the org
// directory itself for ".", else the path inside it, with a trailing
// "/" on a folder.
func (m *Model) scopeLabel() string {
	scope := path.Clean(m.scope)
	if scope == "." {
		return m.ws.Dir
	}
	if m.loadedFile(filepath.Join(m.ws.Dir, filepath.FromSlash(scope))) != nil || path.Ext(scope) == ".org" {
		return scope
	}
	return scope + "/"
}
