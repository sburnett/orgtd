package ui

import (
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sburnett/orgtd/internal/org"
)

// gSOn presses "gS" on the entry titled title, with a few more
// property names in the workspace — on another entry — to complete.
func gSOn(t *testing.T, m Model, title string) Model {
	t.Helper()
	m.cursor = findRow(t, m, untaggedTitle)
	other := m.currentHeadline()
	other.SetProperty("CREATED", "[2026-09-01 Tue 09:00]")
	other.SetProperty("CONTEXT", "office")
	other.SetProperty("Effort", "1:00")
	m.cursor = findRow(t, m, title)
	m = sendKey(m, "g")
	return sendKey(m, "S")
}

func TestGSAddsAPropertyAtTheEndOfTheDrawer(t *testing.T) {
	m := gSOn(t, New(loadFixture(t)), rfcTitle)
	if m.mode != insertMode || m.ins.propKey == nil {
		t.Fatalf("mode %v, propKey %v; want insert mode on a new property's name", m.mode, m.ins.propKey)
	}
	if got := m.ins.buf.lines[m.ins.propKey.row-1]; !strings.HasPrefix(got, ":CAPTURED_AT:") {
		t.Errorf("new property after %q, want after the drawer's last property", got)
	}
	m = typeKeys(m, "cr")
	m = sendKey(m, "tab")
	if got := m.ins.propKey.key; got != "CREATED" {
		t.Fatalf("Tab completed %q to %q, want CREATED", "cr", got)
	}
	m = sendKey(m, "enter")
	if m.ins.propKey != nil {
		t.Fatalf("Enter stayed on the name")
	}
	m = typeKeys(m, "soon")
	m = sendKey(m, "esc")
	h := m.currentHeadline()
	if got := h.Properties["CREATED"]; got != "soon" {
		t.Errorf("CREATED = %q, want soon (props %v)", got, h.Properties)
	}
	m = sendKey(m, "u")
	if _, ok := m.currentHeadline().Properties["CREATED"]; ok {
		t.Errorf("undo left CREATED behind")
	}
}

func TestGSDoesNotOfferPropertiesTheEntryHas(t *testing.T) {
	m := gSOn(t, New(loadFixture(t)), rfcTitle)
	m = typeKeys(m, "CA")
	if got := m.propertyKeyMatches(); len(got) != 0 {
		t.Errorf("matches for CA = %q, want none: the entry has CAPTURED_AT", got)
	}
	m = sendKey(m, "u") // "CAU" — still nothing
	m = press(m, tea.KeyBackspace)
	m = press(m, tea.KeyBackspace)
	m = typeKeys(m, "I")
	if slices.Contains(m.propertyKeyMatches(), "ID") {
		t.Errorf("ID offered, but the entry has it")
	}
}

func TestGSAllowsADuplicateTypedOut(t *testing.T) {
	m := gSOn(t, New(loadFixture(t)), rfcTitle)
	m = typeKeys(m, "ID")
	m = sendKey(m, "tab") // nothing to complete: on to the value
	if m.ins.propKey != nil {
		t.Fatalf("Tab on a name with nothing to complete stayed on it")
	}
	m = typeKeys(m, "second")
	m = sendKey(m, "esc")
	// What's saved: the entry's text as typed (see org.Headline.src).
	text := org.RenderSubtree(m.currentHeadline(), func(*org.Headline) bool { return false })
	if !strings.Contains(text, ":ID: 1f2a3b4c-0002") || !strings.Contains(text, ":ID: second") {
		t.Errorf("saved text lost one of the two IDs:\n%s", text)
	}
}

func TestGSChoosesFromTheList(t *testing.T) {
	m := gSOn(t, New(loadFixture(t)), rfcTitle)
	matches := m.propertyKeyMatches()
	if len(matches) < 2 {
		t.Fatalf("matches %q, want at least two", matches)
	}
	m = press(m, tea.KeyDown)
	m = press(m, tea.KeyDown)
	if rs, _, _ := m.propertyKeyDisplay(); string(rs) != ":"+matches[1]+":" {
		t.Errorf("drawn as %q, want the second match shown", string(rs))
	}
	m = sendKey(m, "enter")
	if m.ins.propKey != nil || m.ins.buf.lines[m.ins.buf.row] != ":"+matches[1]+": " {
		t.Errorf("line %q, want the chosen name with the caret on its value", m.ins.buf.lines[m.ins.buf.row])
	}
}

func TestGSLeftEmptyAddsNothing(t *testing.T) {
	m := New(loadFixture(t))
	m.cursor = findRow(t, m, untaggedTitle)
	m.currentHeadline().DeleteProperty("ID")
	before := entryEditText(m.currentHeadline())
	m = sendKey(m, "g")
	m = sendKey(m, "S")
	if !strings.Contains(m.ins.buf.String(), ":PROPERTIES:") {
		t.Fatalf("no drawer added for the new property:\n%s", m.ins.buf.String())
	}
	m = sendKey(m, "esc")
	if got := entryEditText(m.currentHeadline()); got != before {
		t.Errorf("entry = %q, want it unchanged, %q", got, before)
	}

	// Tab past it with nothing typed: on to the body, the drawer gone.
	m = sendKey(m, "g")
	m = sendKey(m, "S")
	m = sendKey(m, "tab")
	if m.ins.propKey != nil || strings.Contains(m.ins.buf.String(), ":PROPERTIES:") {
		t.Errorf("Tab past an empty name left it behind:\n%s", m.ins.buf.String())
	}
	if b := m.ins.buf; b.row != len(b.lines)-1 {
		t.Errorf("caret at %q, want the body", insertWhere(m))
	}
}
