package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"

	"github.com/sburnett/orgtd/internal/config"
	"github.com/sburnett/orgtd/internal/org"
	"github.com/sburnett/orgtd/internal/workspace"
)

// folderFixture is a workspace with a top-level file, a file in a
// subfolder, a hidden calendar file and a stray dotfile.
func folderFixture() (ws *workspace.Workspace, task, ref *org.Headline) {
	task = &org.Headline{Level: 1, Keyword: "TODO", Title: "Pay the bill", Tags: []string{"@alice"}}
	ref = &org.Headline{Level: 1, Keyword: "NEXT", Title: "Wifi passwords", Tags: []string{"@alice"}}
	ref.Body = []string{"guest: hunter2"}
	ws = &workspace.Workspace{Dir: "refdir", Files: []*org.File{
		{Path: filepath.Join("refdir", ".calendar.org"), Headlines: []*org.Headline{{Level: 1, Title: "An event"}}},
		{Path: filepath.Join("refdir", ".stray.org"), Headlines: []*org.Headline{{Level: 1, Title: "Hidden"}}},
		{Path: filepath.Join("refdir", "projects.org"), Headlines: []*org.Headline{task}},
		{Path: filepath.Join("refdir", "reference", "home.org"), Headlines: []*org.Headline{ref}},
		{Path: filepath.Join("refdir", "reference", "deeper", "x.org"), Headlines: []*org.Headline{{Level: 1, Title: "Deeper"}}},
	}}
	return ws, task, ref
}

func rowTitles(m Model) []string {
	var out []string
	for _, r := range m.rows {
		switch r.kind {
		case rowFile:
			out = append(out, "file:"+m.ws.Rel(r.file))
		case rowBody:
		default:
			if r.headline != nil {
				out = append(out, r.headline.Title)
			}
		}
	}
	return out
}

func runEdit(m Model, cmd string) Model {
	return sendKey(typeKeys(m, ":"+cmd), "enter")
}

func TestEditDotShowsOnlyTheTopLevelsVisibleFiles(t *testing.T) {
	ws, _, _ := folderFixture()
	m := runEdit(New(ws), "e reference") // away, then back
	m = runEdit(m, "e .")
	if got, want := strings.Join(rowTitles(m), "|"), "file:projects.org|Pay the bill"; got != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
	if line := m.normalStatusLine(); !strings.Contains(line, " refdir ") {
		t.Errorf("status line = %q, want the org directory", line)
	}
}

func TestEditFolderShowsTheFilesDirectlyInIt(t *testing.T) {
	for _, arg := range []string{"reference", "reference/", "./reference"} {
		ws, _, _ := folderFixture()
		m := runEdit(New(ws), "e "+arg)
		if got, want := strings.Join(rowTitles(m), "|"), "file:reference/home.org|Wifi passwords"; m.view != pathView || got != want {
			t.Errorf(":e %s: view %d rows %q, want %q (message %q)", arg, m.view, got, want, m.message)
		}
		if line := m.normalStatusLine(); !strings.Contains(line, " reference/ ") {
			t.Errorf(":e %s: status line = %q, want reference/", arg, line)
		}
	}
}

func TestEditFileShowsJustThatFile(t *testing.T) {
	ws, _, _ := folderFixture()
	m := runEdit(New(ws), "e reference/deeper/x")
	// No header row: the status line names the file.
	if got, want := strings.Join(rowTitles(m), "|"), "Deeper"; got != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
	// A dotfile opened by name shows, though no folder view lists it.
	m = runEdit(m, "e .stray")
	if got, want := strings.Join(rowTitles(m), "|"), "Hidden"; got != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
	// The calendar file opens its own view.
	m = runEdit(m, "e .calendar.org")
	if m.view != calendarView {
		t.Errorf("view = %d, want calendarView", m.view)
	}
}

// indentOf is how many columns of r's rendering come before its title.
func indentOf(t *testing.T, m Model, title string) int {
	t.Helper()
	line := stripANSI(m.renderRow(m.rows[findRow(t, m, title)]))
	return strings.Index(line, title)
}

func TestSingleFileViewIsOneLevelFurtherLeft(t *testing.T) {
	child := &org.Headline{Level: 2, Title: "Child"}
	top := &org.Headline{Level: 1, Title: "Top", Children: []*org.Headline{child}, Body: []string{"top body"}}
	child.Parent = top
	ws := &workspace.Workspace{Dir: "d", Files: []*org.File{{Path: filepath.Join("d", "a.org"), Headlines: []*org.Headline{top}}}}

	folder := runEdit(New(ws), "e .")
	file := runEdit(New(ws), "e a")
	if !file.headerless || folder.headerless {
		t.Fatalf("headerless: file view %v, folder view %v", file.headerless, folder.headerless)
	}
	for _, title := range []string{"Top", "Child"} {
		if f, d := indentOf(t, file, title), indentOf(t, folder, title); f != d-2 {
			t.Errorf("%s starts at column %d in the file view, %d in the folder view; want 2 further left", title, f, d)
		}
	}
	body := func(m Model) int {
		for _, r := range m.rows {
			if r.kind == rowBody {
				line := stripANSI(m.renderRow(r))
				return strings.Index(line, "top body")
			}
		}
		t.Fatal("no body row")
		return 0
	}
	if f, d := body(file), body(folder); f != d-2 {
		t.Errorf("body starts at column %d in the file view, %d in the folder view; want 2 further left", f, d)
	}

	// Switching back to a folder view restores the usual indentation.
	file = runEdit(file, "e .")
	if file.headerless || indentOf(t, file, "Top") != indentOf(t, folder, "Top") {
		t.Errorf("after :e .: headerless %v", file.headerless)
	}
}

func TestSingleFileViewKeepsTheHeaderOfAFileWithNothingShown(t *testing.T) {
	m := runEdit(editFixture(t), "e notes")
	if len(m.rows) != 1 || m.rows[0].kind != rowFile || m.headerless {
		t.Fatalf("rows %v headerless %v, want just notes.org's header", rowTitles(m), m.headerless)
	}
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "First\n")
	if got := strings.Join(rowTitles(m), "|"); got != "First" || !m.headerless {
		t.Errorf("after o: rows %q headerless %v, want just the entry", got, m.headerless)
	}
}

func TestEntriesInSubfoldersAreOrdinaryTasks(t *testing.T) {
	ws, _, ref := folderFixture()
	ref.Deadline = &org.Timestamp{Raw: "<" + time.Now().Format("2006-01-02 Mon") + ">"}
	m := New(ws)
	m.switchToView(agendaView)
	found := false
	for _, r := range m.rows {
		found = found || r.headline == ref
	}
	if !found {
		t.Error("agenda leaves out a reference/ entry with a deadline today")
	}

	m = runEdit(m, "e reference")
	m.cursor = findRow(t, m, "Wifi passwords")
	if line := stripANSI(m.renderRow(m.rows[m.cursor])); !strings.Contains(line, "NEXT") || !strings.Contains(line, "<") {
		t.Errorf("row = %q, want its keyword and deadline shown", line)
	}
}

func TestEnterFromAgendaOpensTheEntrysFolder(t *testing.T) {
	ws, _, ref := folderFixture()
	ref.Deadline = &org.Timestamp{Raw: "<" + time.Now().Format("2006-01-02 Mon") + ">"}
	m := New(ws)
	m.switchToView(agendaView)
	m.cursor = findRow(t, m, "Wifi passwords")
	m = sendKey(m, "enter")
	if m.view != pathView || m.scope != "reference" || m.currentHeadline() != ref {
		t.Errorf("after Enter: view %d scope %q on %v; want reference/ on the entry", m.view, m.scope, m.currentHeadline())
	}
	m = sendKey(m, "ctrl+o")
	if m.view != agendaView {
		t.Errorf("ctrl-o: view %d, want back in the agenda", m.view)
	}
}

func TestJumpListRemembersWhichFolder(t *testing.T) {
	ws, _, ref := folderFixture()
	m := runEdit(New(ws), "e reference")
	m = runEdit(m, "e .")
	m = sendKey(m, "ctrl+o")
	if m.view != pathView || m.scope != "reference" {
		t.Fatalf("ctrl-o: view %d scope %q, want reference", m.view, m.scope)
	}
	m = sendKey(sendKey(m, "g"), "i")
	if m.scope != "." {
		t.Errorf("gi: scope %q, want .", m.scope)
	}
	// A mark outside the folder showing switches to the mark's own folder.
	m = runEdit(m, "e reference")
	m.cursor = findRow(t, m, "Wifi passwords")
	m = sendKey(sendKey(m, "m"), "a")
	m = runEdit(m, "e .")
	m = sendKey(sendKey(m, "'"), "a")
	if m.scope != "reference" || m.currentHeadline() != ref {
		t.Errorf("'a: scope %q on %v, want reference/ on the marked entry", m.scope, m.currentHeadline())
	}
}

func TestTagsViewListsEntriesFromEveryFolder(t *testing.T) {
	ws, task, ref := folderFixture()
	m := New(ws)
	m.switchToView(tagsView)
	var got []*org.Headline
	for _, r := range m.rows {
		if r.kind == rowTagsItem && r.tagsItemTag == "@alice" {
			got = append(got, r.headline)
		}
	}
	if len(got) != 2 || got[0] != task || got[1] != ref {
		t.Errorf("@alice entries = %v, want the task and the reference/ entry", got)
	}
}

func TestFileNamedLikeASpecialFileInAFolderIsNotThatFile(t *testing.T) {
	inbox := &org.Headline{Level: 1, Title: "Real inbox item"}
	imposter := &org.Headline{Level: 1, Title: "Reference note"}
	ws := &workspace.Workspace{Dir: "refdir", Files: []*org.File{
		{Path: filepath.Join("refdir", "inbox.org"), Headlines: []*org.Headline{inbox}},
		{Path: filepath.Join("refdir", "reference", "inbox.org"), Headlines: []*org.Headline{imposter}},
	}}
	m := New(ws)
	if f := m.findInboxFile(); f == nil || f.Headlines[0] != inbox {
		t.Errorf("findInboxFile picked %v, want the top-level inbox.org", f)
	}
}

func TestDefaultViewCanBeAFolder(t *testing.T) {
	ws, _, _ := folderFixture()
	cfg := config.Default()
	cfg.DefaultView = "reference"
	m := New(ws, WithConfig(cfg))
	if m.view != pathView || m.scope != "reference" || len(m.jumpList) != 0 {
		t.Errorf("view %d scope %q jumps %d; want reference/, no jumps", m.view, m.scope, len(m.jumpList))
	}
}

func editFixture(t *testing.T) Model {
	t.Helper()
	return New(loadFixtureCopy(t))
}

func TestEditCreatesAnEmptyFileInANewFolder(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e projects/house")
	if m.view != pathView || m.scope != "projects/house.org" {
		t.Fatalf("view = %d scope %q, want the new file (message %q)", m.view, m.scope, m.message)
	}
	if r := m.rows[m.cursor]; r.kind != rowFile || filepath.Base(r.file.Path) != "house.org" {
		t.Errorf("cursor row = %+v, want house.org's header", r)
	}
	// Like vim, a new file isn't written — nor its directory created —
	// until :w saves an edit to it.
	if _, err := os.Stat(filepath.Join(m.ws.Dir, "projects")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("projects/ stat err = %v, want not created yet", err)
	}
	if !strings.Contains(m.message, `"projects/house.org" [New]`) {
		t.Errorf("message = %q", m.message)
	}
	// It's already a folder, though, as far as :e is concerned.
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Roof\n")
	m = runEdit(m, "e projects")
	if got := strings.Join(rowTitles(m), "|"); got != "file:projects/house.org|Roof" {
		t.Errorf(":e projects rows = %q", got)
	}
}

func TestEditedNewFileInAFolderIsWrittenAndCommittedOnlyByW(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e reference/wifi")
	path := filepath.Join(m.ws.Dir, "reference", "wifi.org")

	// Untouched, it isn't dirty: :w writes nothing and :q doesn't object.
	if msg, ok := m.writeAllResult(false); !ok || msg != "No changes to write" {
		t.Errorf(":w on an untouched new file = %q, %v", msg, ok)
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat after :w with no edits: %v, want not written", err)
	}

	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Network: home\n")
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat after adding an entry: %v, want still not written before :w", err)
	}
	if msg, ok := m.writeAllResult(false); !ok {
		t.Fatalf(":w = %q, want success", msg)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "* Network: home\n" {
		t.Errorf("file on disk = %q, %v", data, err)
	}
	repo, err := git.PlainOpen(m.ws.Dir)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := repo.Head()
	c, _ := repo.CommitObject(head.Hash())
	if _, err := c.File("reference/wifi.org"); err != nil {
		t.Errorf("reference/wifi.org not in the save's commit: %v", err)
	}
}

func TestNewFileCreatedOnDiskMeanwhileIsNotClobbered(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")

	path := filepath.Join(m.ws.Dir, "notes.org")
	if err := os.WriteFile(path, []byte("* Theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if msg, ok := m.writeAllResult(false); ok || !strings.Contains(msg, "Conflict in notes.org") {
		t.Errorf(":w = %q, %v; want refused", msg, ok)
	}
	if data, _ := os.ReadFile(path); string(data) != "* Theirs\n" {
		t.Errorf("file on disk = %q, want untouched", data)
	}
	if msg, ok := m.writeAllResult(true); !ok {
		t.Fatalf(":w! = %q", msg)
	}
	if data, _ := os.ReadFile(path); string(data) != "* Mine\n" {
		t.Errorf("file on disk after :w! = %q", data)
	}
}

func TestReloadOfUnwrittenNewFileDiscardsItsEdits(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")
	m = runEdit(m, "e! notes")
	f := m.loadedFile(filepath.Join(m.ws.Dir, "notes.org"))
	if f == nil || !f.New || len(f.Headlines) != 0 || m.dirty[f] {
		t.Errorf("after :e! = %+v (dirty %v), message %q; want an empty, clean new file", f, f != nil && m.dirty[f], m.message)
	}
}

func TestEditOnAnExistingFileShowsItWithTheCursorOnItsFirstEntry(t *testing.T) {
	m := editFixture(t)
	n := len(m.ws.Files)
	m = runEdit(m, "edit projects.org")
	if len(m.ws.Files) != n {
		t.Errorf("files = %d, want %d (nothing created)", len(m.ws.Files), n)
	}
	if m.view != pathView || m.scope != "projects.org" {
		t.Errorf("view = %d scope %q, want projects.org", m.view, m.scope)
	}
	f := m.loadedFile(filepath.Join(m.ws.Dir, "projects.org"))
	if m.cursor != 0 || m.currentHeadline() != f.Headlines[0] {
		t.Errorf("cursor %d on %v, want the first entry", m.cursor, m.currentHeadline())
	}
	if line := m.normalStatusLine(); !strings.Contains(line, " projects.org ") {
		t.Errorf("status line = %q, want the file named", line)
	}
	if m.message != "" {
		t.Errorf("message = %q, want none", m.message)
	}
}

func TestEditLoadsAFileCreatedOutsideOrgtd(t *testing.T) {
	m := editFixture(t)
	path := filepath.Join(m.ws.Dir, "reference", "later.org")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("* From a shell\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = runEdit(m, "e reference/later.org")
	if m.view != pathView || !strings.Contains(strings.Join(rowTitles(m), "|"), "From a shell") {
		t.Errorf("view %d rows %v, want the loaded file", m.view, rowTitles(m))
	}
	if strings.Contains(m.message, "[New]") {
		t.Errorf("message = %q, the file already existed", m.message)
	}
}

func TestEditRejectsPathsOutsideTheScannedFolders(t *testing.T) {
	for _, arg := range []string{"", ".scratch/x", "../x", "/etc/x", "~/x", ".git/x", ".git", `a\b`, ".#lock"} {
		m := editFixture(t)
		n, view := len(m.ws.Files), m.view
		m = runEdit(m, "e "+arg)
		if len(m.ws.Files) != n || m.view != view || m.message == "" {
			t.Errorf(":e %q: files %d→%d, view %d→%d, message %q; want refused with a message", arg, n, len(m.ws.Files), view, m.view, m.message)
		}
	}
}

func TestEditCompletionListsFoldersAndFilesOneLevelAtATime(t *testing.T) {
	m := editFixture(t)
	for _, p := range []string{"reference/wifi.org", "reference/deeper/x.org", ".hidden.org", ".git/x.org"} {
		full := filepath.Join(m.ws.Dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := func(partial string) string {
		c := m.completeEditArg(partial)
		sortStrings(c)
		return strings.Join(c, " ")
	}
	if g, want := got(""), "inbox.org longfile.org projects.org reference/"; g != want {
		t.Errorf("complete(\"\") = %q, want %q", g, want)
	}
	if g, want := got("reference/"), "reference/deeper/ reference/wifi.org"; g != want {
		t.Errorf("complete(reference/) = %q, want %q", g, want)
	}
	if g, want := got("."), ".hidden.org"; g != want {
		t.Errorf("complete(.) = %q, want %q", g, want)
	}
}

// leaveFile moves the window off a single-file view, onto the org
// directory.
func leaveFile(m Model) Model { return runEdit(m, "e .") }

// notesLoaded reports whether notes.org is in the workspace and whether
// any row of the active window shows it.
func notesLoaded(m Model) (loaded, shown bool) {
	f := m.loadedFile(filepath.Join(m.ws.Dir, "notes.org"))
	for _, r := range m.rows {
		if r.file != nil && filepath.Base(r.file.Path) == "notes.org" {
			shown = true
		}
	}
	return f != nil, shown
}

func TestUntouchedNewFileIsDroppedOnceTheCursorLeavesIt(t *testing.T) {
	m := editFixture(t)
	n := len(m.ws.Files)
	m = runEdit(m, "e notes")
	if loaded, shown := notesLoaded(m); !loaded || !shown {
		t.Fatalf("after :e notes: loaded %v, shown %v; want both", loaded, shown)
	}
	m = leaveFile(m)
	if loaded, shown := notesLoaded(m); loaded || shown {
		t.Errorf("after moving off: loaded %v, shown %v; want neither", loaded, shown)
	}
	if len(m.ws.Files) != n {
		t.Errorf("files = %d, want %d", len(m.ws.Files), n)
	}
}

func TestUntouchedNewFileIsDroppedByEditingAnother(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notse")
	m = runEdit(m, "e notes")
	if m.loadedFile(filepath.Join(m.ws.Dir, "notse.org")) != nil {
		t.Errorf("the mistyped notse.org is still loaded")
	}
	if r := m.rows[m.cursor]; r.kind != rowFile || filepath.Base(r.file.Path) != "notes.org" {
		t.Errorf("cursor row = %+v, want notes.org's header", r)
	}
}

func TestNewFileWithEntriesIsKept(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")
	m = leaveFile(m)
	if loaded, _ := notesLoaded(m); !loaded {
		t.Errorf("notes.org with an entry was dropped")
	}
}

func TestNewFileEmptiedByUndoIsKeptForRedo(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")
	m = sendKey(m, "u")
	m = leaveFile(m)
	if loaded, _ := notesLoaded(m); !loaded {
		t.Fatalf("notes.org was dropped with its entry still on the redo stack")
	}
	m = sendKey(m, "ctrl+r")
	f := m.loadedFile(filepath.Join(m.ws.Dir, "notes.org"))
	if f == nil || len(f.Headlines) != 1 {
		t.Errorf("after redo, notes.org = %+v; want its entry back", f)
	}
}

func TestNewFileEmptiedByReloadIsDroppedOnceLeft(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")
	m = runEdit(m, "e! notes")
	if loaded, _ := notesLoaded(m); !loaded {
		t.Fatalf("notes.org dropped while the cursor is still on it")
	}
	m = leaveFile(m)
	if loaded, shown := notesLoaded(m); loaded || shown {
		t.Errorf("after :e! and moving off: loaded %v, shown %v; want neither", loaded, shown)
	}
}

func TestUntouchedNewFileIsKeptWhileAnotherWindowIsOnIt(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = runEdit(m, "split")
	m = leaveFile(m)
	if loaded, _ := notesLoaded(m); !loaded {
		t.Fatalf("with the other window on it: dropped")
	}
	m = runEdit(m, "only")
	if loaded, shown := notesLoaded(m); loaded || shown {
		t.Errorf("after closing that window: loaded %v, shown %v; want neither", loaded, shown)
	}
}

func TestJumpBackSkipsADroppedNewFile(t *testing.T) {
	m := editFixture(t)
	m = sendKey(m, "G")
	before := m.rows[m.cursor]
	m = runEdit(m, "e notse") // records before
	m = leaveFile(m)          // records notse.org, then drops it
	for _, e := range m.jumpList {
		if e.file != nil && filepath.Base(e.file.Path) == "notse.org" {
			t.Fatalf("jump list still holds the dropped notse.org: %+v", m.jumpList)
		}
	}
	m = sendKey(m, "ctrl+o")
	if got := m.rows[m.cursor]; got.headline != before.headline || got.file != before.file {
		t.Errorf("ctrl-o landed on %+v, want the position before notse.org, %+v", got, before)
	}
}

func TestUndoTakesAwayANewFileAndRedoBringsItBack(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "agenda")
	m = sendKey(m, "j")
	before := m.rows[m.cursor]
	if before.headline == nil {
		t.Fatalf("agenda row %+v has no headline to come back to", before)
	}
	n := len(m.ws.Files)

	m = runEdit(m, "e notse")
	if m.dirty[m.loadedFile(filepath.Join(m.ws.Dir, "notse.org"))] {
		t.Errorf("an untouched new file reads as unsaved")
	}
	m = sendKey(m, "u")
	if m.loadedFile(filepath.Join(m.ws.Dir, "notse.org")) != nil || len(m.ws.Files) != n {
		t.Fatalf("after u: notse.org still loaded (%d files, want %d)", len(m.ws.Files), n)
	}
	if got := m.rows[m.cursor]; m.view != agendaView || got.headline != before.headline {
		t.Errorf("after u: view %d, row %+v; want back on the agenda row :e was typed on", m.view, got)
	}
	if len(m.dirty) != 0 {
		t.Errorf("after u: dirty = %v, want nothing unsaved", m.dirty)
	}

	m = sendKey(m, "ctrl+r")
	if r := m.rows[m.cursor]; m.view != pathView || m.scope != "notse.org" || r.kind != rowFile || filepath.Base(r.file.Path) != "notse.org" {
		t.Errorf("after ctrl-r: view %d scope %q, row %+v; want notse.org's header", m.view, m.scope, r)
	}
}

func TestUndoStepsBackThroughANewFilesEntriesThenTheFile(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")
	m = sendKey(sendKey(m, "u"), "u")
	if loaded, shown := notesLoaded(m); loaded || shown {
		t.Fatalf("after u u: loaded %v, shown %v; want neither", loaded, shown)
	}
	m = sendKey(sendKey(m, "ctrl+r"), "ctrl+r")
	f := m.loadedFile(filepath.Join(m.ws.Dir, "notes.org"))
	if f == nil || len(f.Headlines) != 1 || !m.dirty[f] {
		t.Errorf("after ctrl-r ctrl-r: notes.org = %+v (dirty %v); want its entry back, unsaved", f, f != nil && m.dirty[f])
	}
}

func TestUndoDoesNotTakeAwayASavedNewFile(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notes")
	m = sendKey(m, "o")
	m = commitTentative(t, m, nil, "Mine\n")
	if msg, ok := m.writeAllResult(false); !ok {
		t.Fatalf(":w = %q", msg)
	}
	m = sendKey(sendKey(m, "u"), "u")
	if loaded, _ := notesLoaded(m); !loaded {
		t.Errorf("u took away notes.org after it was saved")
	}
	if m.message != "Already at oldest change" {
		t.Errorf("message = %q, want the creation no longer undoable", m.message)
	}
}

func TestDroppedNewFileLeavesNothingToUndo(t *testing.T) {
	m := editFixture(t)
	m = runEdit(m, "e notse")
	m = leaveFile(m) // drops it
	m = sendKey(m, "u")
	if m.message != "Already at oldest change" {
		t.Errorf("message = %q, want nothing left to undo", m.message)
	}
}

func sortStrings(s []string) { slices.Sort(s) }
