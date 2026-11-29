package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sburnett/orgtd/internal/org"
)

// press sends one non-rune key.
func press(m Model, k tea.KeyType) Model {
	updated, _ := m.Update(tea.KeyMsg{Type: k})
	return updated.(Model)
}

// meetingsModel is the fixture with two synced recurring meetings, the
// cursor on "Call the vet about Fido's checkup", and that entry's
// headline. attached, if any, are series IDs attached to it first, each
// with its link snapshot.
func meetingsModel(t *testing.T, attached ...string) (Model, *org.Headline) {
	t.Helper()
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, "calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	h := m.currentHeadline()
	titles := map[string]string{"series-standup": "Weekly Standup", "series-planning": "Sprint Planning"}
	eids := map[string]string{"series-standup": "standup-1", "series-planning": "planning-1"}
	var links []org.Link
	for _, id := range attached {
		links = append(links, org.Link{URL: "https://calendar.google.com/event?eid=" + eids[id], Description: titles[id]})
	}
	if len(attached) > 0 {
		h.SetProperty("GCAL_RECURRING_EVENT_IDS", strings.Join(attached, " "))
		h.SetProperty("GCAL_RECURRING_EVENT_LINKS", org.FormatLinks(links))
	}
	return m, h
}

// drawnInsert is insert mode's buffer as drawn, ANSI stripped.
func drawnInsert(m Model) string {
	lines, _ := m.insertEditorLines("", "", m.insertBg())
	var out []string
	for _, l := range lines {
		out = append(out, strings.TrimRight(stripANSI(l), " "))
	}
	return strings.Join(out, "\n")
}

func TestInsertShowsMeetingsLineInsteadOfProperties(t *testing.T) {
	m, _ := meetingsModel(t, "series-standup", "series-planning")
	m = sendKey(m, "i")

	text := m.ins.buf.String()
	if strings.Contains(text, "GCAL_") {
		t.Errorf("buffer still holds the meeting properties:\n%s", text)
	}
	drawn := drawnInsert(m)
	if !strings.Contains(drawn, ":MEETINGS: [Weekly Standup] [Sprint Planning]") {
		t.Errorf("drawn buffer missing the meetings line:\n%s", drawn)
	}
}

func TestInsertUnchangedMeetingsRecordNothing(t *testing.T) {
	m, h := meetingsModel(t, "series-standup")
	// Another property after them, so they aren't the drawer's last.
	h.SetProperty("LAST_REPEAT", "[2026-11-01 Sun 09:00]")
	h.SetProperty("GCAL_EVENT_IDS", "kickoff-1")
	before := entryEditText(h)

	m = sendKey(m, "i")
	m = press(m, tea.KeyEsc)

	if got := len(m.history.actions); got != 0 {
		t.Errorf("undo stack = %d, want nothing recorded", got)
	}
	if got := entryEditText(m.currentHeadline()); got != before {
		t.Errorf("entry changed:\n%s\nwant:\n%s", got, before)
	}
}

func TestMovingDownLandsOnMeetingAndDeleteDetaches(t *testing.T) {
	m, _ := meetingsModel(t, "series-standup", "series-planning")
	m = sendKey(m, "i")
	for m.ins.meet == nil || !m.ins.meet.active {
		if m.ins.buf.row > 10 {
			t.Fatalf("never reached the meetings line")
		}
		m = press(m, tea.KeyDown)
	}
	if m.ins.meet.idx != 0 {
		t.Fatalf("caret on meeting %d, want the first", m.ins.meet.idx)
	}
	m = press(m, tea.KeyDelete)
	m = press(m, tea.KeyEsc)

	h := m.currentHeadline()
	if got := h.Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-planning" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want series-planning", got)
	}
	want := "[[https://calendar.google.com/event?eid=planning-1][Sprint Planning]]"
	if got := h.Properties["GCAL_RECURRING_EVENT_LINKS"]; got != want {
		t.Errorf("GCAL_RECURRING_EVENT_LINKS = %q, want %q", got, want)
	}
}

func TestMeetingsLineSlotAttachesAndStaysInInsertMode(t *testing.T) {
	m, _ := meetingsModel(t, "series-standup")
	m = sendKey(m, "i")
	for m.ins.meet == nil || !m.ins.meet.active {
		m = press(m, tea.KeyDown)
	}
	m = press(m, tea.KeyEnd)
	if !inMeetingSlot(m) {
		t.Fatalf("End didn't reach the slot")
	}
	m = typeKeys(m, "plan")
	m = press(m, tea.KeyEnter)
	if m.mode != insertMode {
		t.Fatalf("Enter in an ordinary session ended insert mode")
	}
	if drawn := drawnInsert(m); !strings.Contains(drawn, "[Weekly Standup] [Sprint Planning] [") {
		t.Errorf("drawn line after attaching:\n%s", drawn)
	}
	m = press(m, tea.KeyEsc)
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup series-planning" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want both", got)
	}
}

func TestGMOnEntryWithoutDrawerLeavesItUntouchedOnEsc(t *testing.T) {
	m, _ := meetingsModel(t)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	h := m.currentHeadline()
	h.PropertyOrder, h.Properties = nil, nil
	before := entryEditText(h)

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	if drawn := drawnInsert(m); !strings.Contains(drawn, ":PROPERTIES:\n:MEETINGS: [ ]\n:END:") {
		t.Errorf("gM didn't add a drawer with the meetings line:\n%s", drawn)
	}
	m = press(m, tea.KeyEsc)
	if got := entryEditText(m.currentHeadline()); got != before {
		t.Errorf("entry changed:\n%s\nwant:\n%s", got, before)
	}
	if got := len(m.history.actions); got != 0 {
		t.Errorf("undo stack = %d, want nothing recorded", got)
	}
}

func TestEditsBesideMeetingsLineCantReachIntoIt(t *testing.T) {
	m, _ := meetingsModel(t, "series-standup")
	m = sendKey(m, "i")
	row := m.meetingsRow()
	m.ins.buf.row, m.ins.buf.col = row+1, 0 // the start of ":END:"
	lines := slices.Clone(m.ins.buf.lines)

	m = press(m, tea.KeyBackspace)
	if !slices.Equal(m.ins.buf.lines, lines) {
		t.Errorf("Backspace joined a line into the meetings line:\n%s", m.ins.buf.String())
	}
}

func TestCtrlGHandsEditorTheMeetingProperties(t *testing.T) {
	m, _ := meetingsModel(t, "series-standup")
	m = sendKey(m, "i")
	m = press(m, tea.KeyCtrlG)
	if text := m.ins.buf.String(); !strings.Contains(text, ":GCAL_RECURRING_EVENT_IDS: series-standup") {
		t.Errorf("buffer handed to the editor lacks the properties:\n%s", text)
	}
}

func TestChoosingKeywordKeepsMeetings(t *testing.T) {
	m, _ := meetingsModel(t, "series-standup")
	m = sendKey(m, "I")
	m = sendKey(m, "n") // NEXT
	m = press(m, tea.KeyEsc)
	h := m.currentHeadline()
	if h.Keyword != "NEXT" {
		t.Fatalf("keyword = %q, want NEXT", h.Keyword)
	}
	if got := h.Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want it kept", got)
	}
}

func TestGMLeavingLineMakesOrdinaryEdit(t *testing.T) {
	m, _ := meetingsModel(t)
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = press(m, tea.KeyLeft) // no meetings before the slot: off the line
	if m.mode != insertMode || m.ins.meet.active {
		t.Fatalf("← didn't leave the meetings line for the text")
	}
	if m.ins.meet.oneShot {
		t.Errorf("still a one-shot gM session after leaving the line")
	}
}

func TestWindowPickerLines(t *testing.T) {
	var lines []string
	for i := 0; i < 50; i++ {
		lines = append(lines, string(rune('A'+i%26))+string(rune('a'+i/26)))
	}
	id := func(s string) string { return s }
	for idx := 0; idx < 50; idx++ {
		out := windowPickerLines(lines, idx, 20, id)
		if len(out) > 20 {
			t.Fatalf("idx %d: %d rows", idx, len(out))
		}
		found := false
		for _, l := range out {
			if l == lines[idx] {
				found = true
			}
		}
		if !found {
			t.Fatalf("idx %d not visible: %v", idx, out)
		}
	}
}
