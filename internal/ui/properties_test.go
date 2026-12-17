package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/sburnett/orgtd/internal/org"
)

// dropProperties empties h's property drawer.
func dropProperties(h *org.Headline) {
	for _, k := range slices.Clone(h.PropertyOrder) {
		h.DeleteProperty(k)
	}
}

// propertyRows is the rendered text of the property rows under the entry
// at idx.
func propertyRows(m Model, idx int) []string {
	var got []string
	for i := idx + 1; i < len(m.rows) && m.rows[i].kind == rowBody && m.rows[i].headline == m.rows[idx].headline; i++ {
		if m.rows[i].prop {
			got = append(got, strings.TrimSpace(stripANSI(m.renderRow(m.rows[i]))))
		}
	}
	return got
}

func TestPropertiesHiddenUntilEntryIsUnfoldedASecondTime(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, rfcTitle)
	if got := propertyRows(m, m.cursor); len(got) != 0 {
		t.Fatalf("properties shown before any unfolding: %q", got)
	}

	// Open (its body shows by default), so Tab opens the second layer.
	m = sendKey(m, "tab")
	want := []string{
		"ID           1f2a3b4c-0002",
		"CAPTURED_AT  [2026-09-05 Sat 16:44]",
	}
	if got := propertyRows(m, m.cursor); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("property rows = %q, want %q: names without colons, values lined up, no :PROPERTIES:/:END:", got, want)
	}
	if r := m.rows[m.cursor+len(want)+1]; r.kind != rowBody || r.prop {
		t.Errorf("row after the properties = %+v, want the body text", r)
	}

	// A third Tab folds it completely.
	m = sendKey(m, "tab")
	h := m.currentHeadline()
	if !m.isFolded(h) {
		t.Errorf("third Tab left the entry open, want it folded")
	}

	// Opening it again starts without the properties.
	m = sendKey(m, "tab")
	if m.isFolded(h) {
		t.Fatalf("Tab didn't reopen the entry")
	}
	if got := propertyRows(m, m.cursor); len(got) != 0 {
		t.Errorf("properties shown on reopening: %q, want them hidden again", got)
	}
}

func TestFoldedEntryOpensItsFirstLayerBeforeItsProperties(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, rfcTitle)
	m = sendKey(m, "z")
	m = sendKey(m, "c")
	m = sendKey(m, "z")
	m = sendKey(m, "o")
	if got := propertyRows(m, m.cursor); len(got) != 0 {
		t.Fatalf("zo on a folded entry showed its properties: %q", got)
	}
	m = sendKey(m, "z")
	m = sendKey(m, "o")
	if got := propertyRows(m, m.cursor); len(got) != 2 {
		t.Errorf("second zo showed %q, want both properties", got)
	}
	m = sendKey(m, "z")
	m = sendKey(m, "c")
	if got := propertyRows(m, m.cursor); len(got) != 0 || !m.isFolded(m.currentHeadline()) {
		t.Errorf("zc left properties %q (folded %v), want the entry folded whole", got, m.isFolded(m.currentHeadline()))
	}
}

func TestLeafWithOnlyPropertiesShowsThemOnFirstTab(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	h := m.currentHeadline()
	if len(h.Children) != 0 || len(h.TrimmedBody()) != 0 || len(h.PropertyOrder) != 2 {
		t.Fatalf("fixture assumption broken: want a leaf with only two properties")
	}
	if line := stripANSI(m.renderRow(m.rows[m.cursor])); !strings.Contains(line, "·") {
		t.Errorf("row = %q, want a leaf's dot: hidden properties add no arrow", line)
	}
	before := len(m.rows)

	m = sendKey(m, "tab")
	if len(m.rows) != before+2 {
		t.Fatalf("rows after Tab = %d, want %d (two property lines)", len(m.rows), before+2)
	}
	if line := stripANSI(m.renderRow(m.rows[m.cursor])); !strings.Contains(line, "▼") {
		t.Errorf("row = %q, want a down arrow while its properties show", line)
	}

	m = sendKey(m, "j")
	if got := m.currentHeadline(); got == h || m.rows[m.cursor].kind == rowBody {
		t.Errorf("j landed on %+v, want the next entry, past the properties", m.rows[m.cursor])
	}
	m = sendKey(m, "k")

	// Tab again just hides them, leaving the cursor where it is.
	m = sendKey(m, "tab")
	if len(m.rows) != before || m.currentHeadline() != h {
		t.Errorf("after the second Tab: %d rows, cursor on %v; want %d rows, cursor still on the leaf", len(m.rows), m.currentHeadline(), before)
	}
}

func TestOpeningEverythingLeavesPropertiesHidden(t *testing.T) {
	m := New(loadFixture(t))
	for _, keys := range [][]string{{"z", "R"}, {"z", "O"}} {
		m.cursor = findRow(t, m, "Ship orgtd v0.1")
		for _, k := range keys {
			m = sendKey(m, k)
		}
		for i, r := range m.rows {
			if r.prop {
				t.Fatalf("after %s: row %d is a property row, want none", strings.Join(keys, ""), i)
			}
		}
	}
}

func TestClosingEverythingHidesShownProperties(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, rfcTitle)
	h := m.currentHeadline()
	m = sendKey(m, "tab")
	if !m.propertiesShown(h) {
		t.Fatalf("Tab didn't show the properties")
	}
	m = sendKey(m, "z")
	m = sendKey(m, "M")
	m = sendKey(m, "z")
	m = sendKey(m, "R")
	if m.propertiesShown(h) {
		t.Errorf("properties still shown after zM then zR, want zM to have hidden them")
	}
}

func TestShownPropertiesSurviveEditingTheEntry(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, rfcTitle)
	h := m.currentHeadline()
	m = sendKey(m, "tab")
	m = sendKey(m, "i")
	m = typeKeys(m, "Re-")
	m = sendKey(m, "esc")
	if m.currentHeadline() == h {
		t.Fatalf("fixture assumption broken: i didn't replace the headline")
	}
	if got := propertyRows(m, m.cursor); len(got) != 2 {
		t.Errorf("properties after editing the entry = %q, want still shown", got)
	}
}

func TestPropertyNameAndValueAreStyledApartFromBody(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, rfcTitle)
	m = sendKey(m, "tab")
	line := m.renderRow(m.rows[m.cursor+1])
	if !strings.Contains(line, m.statusStyle().Render("ID")) {
		t.Errorf("property row = %q, want its name in the status style", line)
	}
	if !strings.Contains(line, m.bodyStyle().Italic(false).Render("1f2a3b4c-0002")) {
		t.Errorf("property row = %q, want its value in the body's color, upright rather than the body's italic", line)
	}
}

func TestLongPropertyValueWrapsUnderItself(t *testing.T) {
	m := New(loadFixture(t))
	m.width, m.height = 50, 40
	m.cursor = findRow(t, m, rfcTitle)
	h := m.currentHeadline()
	h.SetProperty("NOTE", strings.Repeat("word ", 20))
	m.propsShown[h] = true
	m.rebuildRows()

	idx := findRow(t, m, rfcTitle)
	var rows []row
	for i := idx + 1; i < len(m.rows) && m.rows[i].kind == rowBody && m.rows[i].headline == h; i++ {
		if !m.rows[i].prop {
			continue // the title's own wrapped lines, or the body
		}
		if m.rows[i].propKey == "NOTE" || (len(rows) > 0 && m.rows[i].propKey == "") {
			rows = append(rows, m.rows[i])
		}
	}
	if len(rows) < 2 {
		t.Fatalf("NOTE rows = %d, want it wrapped onto several", len(rows))
	}
	first := stripANSI(m.renderRow(rows[0]))
	second := stripANSI(m.renderRow(rows[1]))
	col := strings.Index(first, "word")
	if got := strings.Index(second, "word"); got != col {
		t.Errorf("wrapped value starts at column %d, want %d, under the value:\n%s\n%s", got, col, first, second)
	}
	for _, r := range rows {
		if w := len([]rune(stripANSI(m.renderRow(r)))); w > m.listWidth() {
			t.Errorf("row %q is %d wide, more than %d", stripANSI(m.renderRow(r)), w, m.listWidth())
		}
	}
}

func TestCalendarEventsDoNotShowProperties(t *testing.T) {
	m := New(loadFixture(t))
	h := m.rows[findRow(t, m, rfcTitle)].headline
	m.view = calendarView
	if m.showsProperties(h) {
		t.Errorf("showsProperties in calendarView = true, want only the outline's file and folder views")
	}
}
