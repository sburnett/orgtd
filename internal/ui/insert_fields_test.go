package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// insertAt starts "i" on the entry titled title.
func insertAt(t *testing.T, m Model, title string) Model {
	t.Helper()
	m.cursor = findRow(t, m, title)
	return sendKey(m, "i")
}

// insertWhere describes where insert mode's caret is, for comparing.
func insertWhere(m Model) string {
	switch {
	case m.ins.date != nil && m.ins.date.label != nil:
		return "new deadline"
	case m.ins.propKey != nil:
		return "new property"
	case m.ins.onKeyword:
		return "keyword"
	case m.ins.inTags:
		return "tags"
	case m.ins.meet != nil && m.ins.meet.active:
		return "meetings"
	}
	b := m.ins.buf
	return "line " + string(rune('0'+b.row)) + ": " + string(b.runes(b.row)[b.col:])
}

func TestTabCyclesThroughTheFields(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Read the RFC linked in yesterday's design review")
	want := []string{
		"tags",
		"new deadline",
		"line 2: 1f2a3b4c-0002",
		"line 3: [2026-09-05 Sat 16:44]",
		"new property",
		"line 5: Came up in the API versioning discussion.",
		"keyword",
		"line 0: Read the RFC linked in yesterday's design review",
		"tags",
	}
	for i, w := range want {
		m = sendKey(m, "tab")
		if got := insertWhere(m); got != w {
			t.Fatalf("Tab %d: caret at %q, want %q", i+1, got, w)
		}
	}
	back := []string{
		"line 0: Read the RFC linked in yesterday's design review",
		"keyword",
		"line 5: Came up in the API versioning discussion.",
		"new property",
		"line 3: [2026-09-05 Sat 16:44]",
		"line 2: 1f2a3b4c-0002",
		"new deadline",
		"tags",
	}
	for i, w := range back {
		m = press(m, tea.KeyShiftTab)
		if got := insertWhere(m); got != w {
			t.Fatalf("Shift-Tab %d: caret at %q, want %q", i+1, got, w)
		}
	}
}

func TestShiftTabFromInsideAFieldGoesToThePreviousOne(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Read the RFC linked in yesterday's design review")
	m = press(m, tea.KeyEnd) // still in the title
	m = press(m, tea.KeyShiftTab)
	if got := insertWhere(m); got != "keyword" {
		t.Errorf("Shift-Tab from the title's end: caret at %q, want keyword", got)
	}
	// From the drawer's first line — no field — back to the field
	// before it.
	m = sendKey(m, "tab")
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyShiftTab)
	if got := insertWhere(m); got != "tags" {
		t.Errorf("Shift-Tab from :PROPERTIES:: caret at %q, want tags", got)
	}
	// From inside a property's value, back to its start.
	m = insertAt(t, New(loadFixture(t)), "Read the RFC linked in yesterday's design review")
	m = sendKey(m, "tab") // tags
	m = sendKey(m, "tab") // new deadline
	m = sendKey(m, "tab") // ID
	m = press(m, tea.KeyEnd)
	m = press(m, tea.KeyShiftTab)
	if got := insertWhere(m); got != "line 2: 1f2a3b4c-0002" {
		t.Errorf("Shift-Tab from a property's end: caret at %q, want its value", got)
	}
}

func TestTabStopsAtPlanningDatesAndMeetings(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Follow up with finance about the Q3 budget doc")
	before := m.ins.target.Title
	m = sendKey(m, "tab") // tags
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "line 1: <2026-09-12 Sat>" {
		t.Fatalf("caret at %q, want the deadline", got)
	}
	if _, on := m.onTimestamp(); !on {
		t.Errorf("caret not on the timestamp")
	}
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "line 3: 1f2a3b4c-0003" {
		t.Fatalf("caret at %q, want the ID property's value", got)
	}
	m = sendKey(m, "tab") // CAPTURED_AT
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "meetings" || m.ins.meet.idx != len(m.ins.meet.refs) {
		t.Fatalf("caret at %q, want the meetings line's slot", got)
	}
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "new property" {
		t.Fatalf("caret at %q, want the new property's name", got)
	}
	m = sendKey(m, "tab")
	if b := m.ins.buf; b.row != len(b.lines)-1 || b.lines[b.row] != "" {
		t.Fatalf("caret at %q, want a new, empty body line", insertWhere(m))
	}
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "keyword" {
		t.Fatalf("caret at %q, want it wrapped round to the keyword", got)
	}
	m = sendKey(m, "esc")
	h := m.currentHeadline()
	if h.Title != before || len(h.TrimmedBody()) != 0 || h.Properties["GCAL_EVENT_IDS"] != "evt_finance_sync_0906" {
		t.Errorf("entry changed by tabbing through it: %q, body %q, props %v", h.Title, h.TrimmedBody(), h.Properties)
	}
}

func TestTabChangesADateAndMovesOn(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Follow up with finance about the Q3 budget doc")
	m = sendKey(m, "tab")
	m = sendKey(m, "tab")
	m = sendKey(m, "enter")
	m = typeKeys(m, "2026-12-25")
	m = sendKey(m, "tab")
	if m.ins.date != nil || insertWhere(m) != "line 3: 1f2a3b4c-0003" {
		t.Fatalf("Tab in the date field: caret at %q, field open %v; want the date set, on to the first property", insertWhere(m), m.ins.date != nil)
	}
	if !strings.HasPrefix(m.ins.buf.lines[1], "DEADLINE: <2026-12-25") {
		t.Errorf("planning line %q, want the new deadline", m.ins.buf.lines[1])
	}
	m = press(m, tea.KeyShiftTab)
	if got := insertWhere(m); !strings.HasPrefix(got, "line 1: <2026-12-25") {
		t.Errorf("Shift-Tab back: caret at %q, want the new deadline", got)
	}
}

func TestTabAddsAMeetingsLineAndDropsItUnused(t *testing.T) {
	m, _ := meetingsModel(t)
	m = sendKey(m, "i")
	before := m.ins.buf.String()
	for i := 0; i < 6 && insertWhere(m) != "meetings"; i++ {
		m = sendKey(m, "tab")
	}
	if got := insertWhere(m); got != "meetings" {
		t.Fatalf("caret at %q, want the meetings line, added", got)
	}
	m = sendKey(m, "tab") // the new property's slot
	m = sendKey(m, "tab") // the body
	if m.ins.meet != nil || strings.Contains(m.ins.buf.String(), meetingsLine) {
		t.Fatalf("meetings line left behind with nothing on it:\n%s", m.ins.buf.String())
	}
	if got := strings.TrimRight(m.ins.buf.String(), "\n"); got != before {
		t.Errorf("buffer after tabbing past the meetings = %q, want %q", got, before)
	}

	// Attaching one keeps it.
	m = press(m, tea.KeyShiftTab) // the new property's slot
	m = press(m, tea.KeyShiftTab)
	m = sendKey(m, "enter")
	m = sendKey(m, "tab")
	m = sendKey(m, "esc")
	if h := m.currentHeadline(); h.Properties["GCAL_RECURRING_EVENT_IDS"] == "" {
		t.Errorf("no meeting attached: props %v", h.Properties)
	}
}

func TestTabOnACompleteTagMovesOn(t *testing.T) {
	m := gtOn(t, New(loadFixture(t)), untaggedTitle)
	m = typeKeys(m, "feedback")
	m = sendKey(m, "tab")
	if m.ins.inTags {
		t.Fatalf("Tab on a complete tag stayed in the tags")
	}
	if _, tags := splitTitleTags(m.ins.buf.lines[0]); len(tags) != 1 || tags[0] != "feedback" {
		t.Errorf("tags %q, want [feedback]", tags)
	}
}

func TestTabOffTheKeywordMakesRAnOrdinaryEdit(t *testing.T) {
	m := vetEntry(t)
	m = sendKey(m, "r")
	m = sendKey(m, "tab")
	if m.mode != insertMode || m.ins.statusOnly || insertWhere(m) != "line 0: Call the vet about Fido's checkup" {
		t.Errorf("Tab after r: mode %v statusOnly %v caret %q; want an ordinary edit on the title", m.mode, m.ins.statusOnly, insertWhere(m))
	}
}

func TestTabDropsTheDrawerItAddedForMeetings(t *testing.T) {
	m, _ := meetingsModel(t)
	m.cursor = findRow(t, m, untaggedTitle)
	m.currentHeadline().DeleteProperty("ID")
	m = sendKey(m, "i")
	before := m.ins.buf.String()
	if strings.Contains(before, ":PROPERTIES:") {
		t.Fatalf("fixture entry has a drawer already:\n%s", before)
	}
	m = sendKey(m, "tab") // tags
	m = sendKey(m, "tab") // new deadline
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "meetings" || !strings.Contains(m.ins.buf.String(), ":PROPERTIES:") {
		t.Fatalf("caret at %q, buffer:\n%s\nwant a meetings line in a new drawer", got, m.ins.buf.String())
	}
	m = sendKey(m, "tab") // the new property's slot, in a drawer of its own
	if got := insertWhere(m); got != "new property" || !strings.Contains(m.ins.buf.String(), ":PROPERTIES:") {
		t.Fatalf("caret at %q, buffer:\n%s\nwant a new property in a new drawer", got, m.ins.buf.String())
	}
	m = sendKey(m, "tab") // the body, on a new line
	if got := strings.TrimRight(m.ins.buf.String(), "\n"); got != before {
		t.Errorf("buffer after leaving the meetings = %q, want %q", got, before)
	}
}

func TestTabAddsADeadline(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Read the RFC linked in yesterday's design review")
	m = sendKey(m, "tab") // tags
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "new deadline" || m.ins.buf.lines[1] != "DEADLINE: " {
		t.Fatalf("caret at %q, line 1 %q; want a new deadline's date field", got, m.ins.buf.lines[1])
	}
	m = typeKeys(m, "2026-12-25")
	m = sendKey(m, "tab")
	if got := insertWhere(m); got != "line 3: 1f2a3b4c-0002" {
		t.Fatalf("caret at %q, want on to the first property", got)
	}
	// It's a planning date now, an ordinary stop.
	m = press(m, tea.KeyShiftTab)
	if got := insertWhere(m); !strings.HasPrefix(got, "line 1: <2026-12-25") {
		t.Fatalf("Shift-Tab back: caret at %q, want the new deadline", got)
	}
	m = sendKey(m, "esc")
	if d := m.currentHeadline().Deadline; d == nil || !strings.HasPrefix(d.Raw, "2026-12-25") {
		t.Errorf("deadline = %v, want 2026-12-25", d)
	}
}

func TestTabPastAnEmptyNewDeadlineLeavesNone(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Read the RFC linked in yesterday's design review")
	before := m.ins.buf.String()
	m = sendKey(m, "tab") // tags
	m = sendKey(m, "tab") // new deadline
	m = press(m, tea.KeyShiftTab)
	if got := insertWhere(m); got != "tags" {
		t.Fatalf("Shift-Tab from an empty new deadline: caret at %q, want tags", got)
	}
	m = press(m, tea.KeyLeft) // out of the tags, so they're written back
	if got := m.ins.buf.String(); got != before {
		t.Errorf("buffer = %q, want %q", got, before)
	}
}

func TestNewDeadlineStopGoesBeforeClosed(t *testing.T) {
	m := insertAt(t, New(loadFixture(t)), "Write the design document")
	m = sendKey(m, "tab") // tags
	for i := 0; i < 5 && insertWhere(m) != "new deadline"; i++ {
		m = sendKey(m, "tab")
	}
	line := m.ins.buf.lines[1]
	if insertWhere(m) != "new deadline" || strings.Index(line, "DEADLINE:") > strings.Index(line, "CLOSED:") {
		t.Errorf("caret at %q, planning line %q; want a new deadline before CLOSED", insertWhere(m), line)
	}
}
