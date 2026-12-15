package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sburnett/orgtd/internal/org"
	"github.com/sburnett/orgtd/internal/orgdate"
)

// foldLevelOutline nests three deep under A, and skips a level under B
// (a "***" right under a "*"), which zm/zr count as one step all the
// same. Foldable: A, A1, A1x and B1 (bodies), B (a child). A2 and C have
// nothing to fold.
const foldLevelOutline = `* A
** A1
   a1 body
*** A1x
    deep body
** A2
* B
*** B1
    b1 body
* C
`

func foldLevelModel(t *testing.T) Model {
	t.Helper()
	return *layoutModel(t, foldLevelOutline, 100)
}

// shownLines lists the view's rows as titles, and body lines as "  "
// plus the line, so tests can tell which bodies are open.
func shownLines(m Model) string {
	var out []string
	for _, r := range m.rows {
		switch {
		case r.kind == rowBody:
			out = append(out, "  "+strings.TrimSpace(r.text))
		case r.kind == rowFile:
			out = append(out, "file:"+filepath.Base(r.file.Path))
		case r.headline != nil:
			out = append(out, r.headline.Title)
		}
	}
	return strings.Join(out, "|")
}

func wantShown(t *testing.T, m Model, keys, want string) {
	t.Helper()
	if got := shownLines(m); got != want {
		t.Errorf("after %s:\n got  %s\n want %s", keys, got, want)
	}
}

const (
	shownLevel0 = "file:agenda.org|A|B|C"
	shownLevel1 = "file:agenda.org|A|A1|A2|B|B1|C"
	shownLevel2 = "file:agenda.org|A|A1|  a1 body|A1x|A2|B|B1|  b1 body|C"
	shownLevel3 = "file:agenda.org|A|A1|  a1 body|A1x|  deep body|A2|B|B1|  b1 body|C"
)

func TestFoldMoreStepsDownALevelAtATime(t *testing.T) {
	m := foldLevelModel(t)
	wantShown(t, m, "nothing", shownLevel3)

	m = typeKeys(m, "zm")
	wantShown(t, m, "zm", shownLevel2)
	m = typeKeys(m, "zm")
	wantShown(t, m, "zm zm", shownLevel1)
	m = typeKeys(m, "zm")
	wantShown(t, m, "zm zm zm", shownLevel0)
	m = typeKeys(m, "zm")
	wantShown(t, m, "a 4th zm", shownLevel0)
	if m.foldLevel != 0 {
		t.Errorf("foldLevel = %d after zm at 0, want 0", m.foldLevel)
	}
}

func TestFoldLessStepsUpALevelAtATime(t *testing.T) {
	m := typeKeys(foldLevelModel(t), "zM")
	wantShown(t, m, "zM", shownLevel0)

	m = typeKeys(m, "zr")
	wantShown(t, m, "zM zr", shownLevel1)
	m = typeKeys(m, "zr")
	wantShown(t, m, "zM zr zr", shownLevel2)
	m = typeKeys(m, "zr")
	wantShown(t, m, "zM zr zr zr", shownLevel3)
	m = typeKeys(m, "zr")
	if m.foldLevel != 3 {
		t.Errorf("foldLevel = %d after zr past the deepest fold, want 3", m.foldLevel)
	}
}

func TestFoldCloseAndOpenEverything(t *testing.T) {
	m := typeKeys(foldLevelModel(t), "zM")
	wantShown(t, m, "zM", shownLevel0)
	m = typeKeys(m, "zR")
	wantShown(t, m, "zM zR", shownLevel3)
}

func TestFoldLevelCounts(t *testing.T) {
	m := typeKeys(foldLevelModel(t), "2zm")
	wantShown(t, m, "2zm", shownLevel1)

	// Capped at the deepest fold, so one zm afterwards is one step down.
	m = typeKeys(m, "9zr")
	wantShown(t, m, "9zr", shownLevel3)
	m = typeKeys(m, "zm")
	wantShown(t, m, "9zr zm", shownLevel2)

	// zM and zR take no count, and don't leave it pending either.
	m = typeKeys(m, "3zM")
	wantShown(t, m, "3zM", shownLevel0)
	m = typeKeys(m, "j")
	if m.pendingCount != 0 {
		t.Errorf("pendingCount = %d after 3zM j, want 0", m.pendingCount)
	}
}

// zo/zc fold one entry without changing the level, as in vim: the next
// zm/zr refolds everything from the level as it was.
func TestFoldLevelIgnoresSingleFolds(t *testing.T) {
	m := typeKeys(foldLevelModel(t), "zM")
	m.cursor = findRow(t, m, "B")
	m = typeKeys(m, "zo")
	m = typeKeys(m, "zr")
	wantShown(t, m, "zM, zo on B, zr", shownLevel1)

	m.cursor = findRow(t, m, "A1")
	m = typeKeys(m, "zo")
	m = typeKeys(m, "zm")
	wantShown(t, m, "zo on A1, zm", shownLevel0)
}

func TestFoldLevelKeepsCursorOnItsFold(t *testing.T) {
	m := foldLevelModel(t)
	m.cursor = findRow(t, m, "A1x")
	m = typeKeys(m, "zM")
	if got := m.currentHeadline(); got == nil || got.Title != "A" {
		t.Errorf("cursor on %v after zM, want A, the fold hiding A1x", got)
	}
}

func TestFoldLevelInFolderAndFileViews(t *testing.T) {
	m := New(loadFixture(t))
	m = typeKeys(m, "zM")
	for _, title := range []string{"Ship orgtd v0.1", "Read the RFC linked in yesterday's design review"} {
		if h := m.rows[findRow(t, m, title)].headline; !m.isFolded(h) {
			t.Errorf("zM in the folder view left %q open", title)
		}
	}
	if rowVisible(m, "Write the design document") {
		t.Errorf("zM in the folder view left a child showing")
	}

	// A file's own view only touches that file's entries.
	m = typeKeys(m, "zR")
	inbox := m.rows[findRow(t, m, "Read the RFC linked in yesterday's design review")].headline
	m = runEdit(m, "e projects")
	m = typeKeys(m, "zM")
	if got, want := strings.Join(rowTitles(m), "|"), "Ship orgtd v0.1|Quarterly planning|Learn Go generics"; got != want {
		t.Errorf("rows after zM in projects.org = %q, want %q", got, want)
	}
	if m.isFolded(inbox) {
		t.Errorf("zM in projects.org folded an entry in inbox.org")
	}
}

func TestFoldOpenEverythingOpensLongLeaves(t *testing.T) {
	m := *layoutModel(t, "* TODO "+longTitle+"\n* Short\n", 50)
	long := m.rows[findRow(t, m, longTitle)].headline
	if !m.isFolded(long) {
		t.Fatalf("a long leaf should start folded")
	}
	m = typeKeys(m, "zR")
	if m.isFolded(long) {
		t.Errorf("zR left a long leaf folded")
	}
	m = typeKeys(m, "zM")
	if !m.isFolded(long) {
		t.Errorf("zM left a long leaf open")
	}
}

func TestFoldLevelInCalendarView(t *testing.T) {
	ws := loadFixture(t)
	base := orgdate.TruncateToDate(time.Now()).Add(9 * time.Hour)
	ev := calendarEventHeadline("standup", base, base.Add(time.Hour))
	ev.Body = []string{"Location: room 1"}
	ws.Files = append(ws.Files, &org.File{
		Path:      filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{ev},
	})
	m := New(ws)
	m.switchToView(calendarView)
	if !m.isFolded(ev) {
		t.Fatalf("a calendar event should start folded")
	}
	m = typeKeys(m, "zR")
	if m.isFolded(ev) || !slices.ContainsFunc(m.rows, func(r row) bool { return r.kind == rowBody && r.headline == ev }) {
		t.Errorf("zR didn't open the event's body")
	}
	m = typeKeys(m, "zm")
	if !m.isFolded(ev) {
		t.Errorf("zm didn't close the event again")
	}
}

func TestFoldLevelDoesNothingInFlatViews(t *testing.T) {
	m := New(loadFixture(t))
	m.switchToView(agendaView)
	before := len(m.collapsed)
	for _, keys := range []string{"zM", "zR", "zm", "zr"} {
		m = typeKeys(m, keys)
	}
	if m.foldLevelSet || len(m.collapsed) != before {
		t.Errorf("fold-level keys in the agenda changed folds: set %v, %d folds, want %d", m.foldLevelSet, len(m.collapsed), before)
	}
}
