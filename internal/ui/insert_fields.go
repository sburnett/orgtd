package ui

import (
	"math"
	"regexp"
	"slices"
	"strings"
)

// Tab and Shift-Tab in insert mode move the caret between the entry's
// fields, in the order they appear in its text: the TODO keyword slot,
// the start of the title, the new tag at the end of the tags, each
// timestamp on the planning line — and the deadline, if it has none —
// each property's value and the meetings line's slot, in drawer order,
// the slot for a new property, and the start of the body — wrapping
// around at either end. A field with nothing in it is still a stop
// where something can be added there (the tags, the deadline, the
// meetings line, a new property, the body): a "virtual" one, made when Tab reaches it. Tab in the
// tags first completes the tag under the caret, if it can (see
// tabCompletesTag).

// fieldKind is one kind of field Tab stops at.
type fieldKind int

const (
	fieldKeyword fieldKind = iota
	fieldTitle
	fieldTags
	fieldPlanning
	fieldNewDeadline
	fieldMeetings
	fieldProperty
	fieldNewProperty
	fieldBody
)

// insertField is one stop for Tab: its kind, which one of that kind it
// is (the nth planning timestamp), and where it starts in insert mode's
// buffer, which orders the fields and tells which one the caret is in.
// The keyword slot sorts before the title, the tags after it. A
// virtual field isn't in the text yet (see above), so the caret is
// never in it.
type insertField struct {
	kind     fieldKind
	nth      int
	row, col int
	virtual  bool
}

// priorityCookieRe matches a priority cookie and the space after it, at
// the start of the title.
var priorityCookieRe = regexp.MustCompile(`^\[#[A-Za-z0-9]\] `)

// insertTitleCol is where the title field starts: past the keyword and
// any priority cookie, as "i" puts the caret (see titleStartCol).
func (m *Model) insertTitleCol() int {
	_, col := m.insertKeyword()
	rest := string(m.ins.buf.runes(0)[col:])
	if loc := priorityCookieRe.FindStringIndex(rest); loc != nil {
		col += loc[1]
	}
	return col
}

// insertBodyRow is the row the entry's body starts on: past the
// planning line and the property drawer — which may be past the end of
// the buffer, for an entry with no body yet.
func (m *Model) insertBodyRow() int {
	lines := m.ins.buf.lines
	if _, end, ok := drawerRows(lines); ok {
		return end + 1
	}
	if len(lines) > 1 && isPlanningLine(lines[1]) {
		return 2
	}
	return 1
}

// insertFields lists the fields Tab stops at, in order.
func (m *Model) insertFields() []insertField {
	var fs []insertField
	if m.ins.keywords {
		fs = append(fs, insertField{kind: fieldKeyword, col: -1})
	}
	fs = append(fs,
		insertField{kind: fieldTitle, col: m.insertTitleCol()},
		insertField{kind: fieldTags, col: math.MaxInt})
	lines := m.ins.buf.lines
	var planning []insertField
	if len(lines) > 1 && isPlanningLine(lines[1]) {
		for i, s := range timestampSpans(lines[1]) {
			planning = append(planning, insertField{kind: fieldPlanning, nth: i, row: 1, col: s[0]})
		}
	}
	if hasLabel := len(lines) > 1 && isPlanningLine(lines[1]) && strings.Contains(lines[1], "DEADLINE:"); !hasLabel && m.ins.keywords {
		// (A "DEADLINE:" whose date was deleted gets no new one.)
		// Where org puts one: before CLOSED, else after the rest.
		at := len(planning)
		if _, closed, ok := m.planningDate("CLOSED"); ok {
			at = slices.IndexFunc(planning, func(f insertField) bool { return f.col == closed[0] })
		}
		planning = slices.Insert(planning, at, insertField{kind: fieldNewDeadline, virtual: true})
	}
	fs = append(fs, planning...)
	body := m.insertBodyRow()
	// Each property, and the meetings line among them (see
	// insert_properties.go).
	fs = append(fs, m.propertyFields()...)
	if m.ins.meet == nil && len(m.meetingIndex().Candidates(m.now())) > 0 {
		// No line yet: Tab adds one, as "gM" does, just before the body.
		fs = append(fs, insertField{kind: fieldMeetings, row: body, virtual: true})
	}
	return append(fs,
		insertField{kind: fieldNewProperty, row: body, virtual: true},
		insertField{kind: fieldBody, row: body})
}

// currentInsertField returns the index among fs of the last field
// starting at or before the caret, -1 if none does, and whether the
// caret is in that field rather than somewhere after it that's no field
// at all (a property line, say).
func (m *Model) currentInsertField(fs []insertField) (cur int, inside bool) {
	row, col := m.ins.buf.row, m.ins.buf.col
	switch {
	case m.ins.onKeyword:
		row, col = 0, -1
	case m.ins.inTags:
		row, col = 0, math.MaxInt
	case m.ins.meet != nil && m.ins.meet.active:
		row, col = m.meetingsRow(), 0
	}
	cur = -1
	for i, f := range fs {
		if f.virtual {
			continue
		}
		if f.row < row || f.row == row && f.col <= col {
			cur = i
		}
	}
	if cur < 0 {
		return cur, false
	}
	switch f := fs[cur]; f.kind {
	case fieldKeyword:
		inside = m.ins.onKeyword
	case fieldTitle:
		inside = row == 0 && !m.ins.inTags && !m.ins.onKeyword
	case fieldTags:
		inside = m.ins.inTags
	case fieldPlanning, fieldProperty:
		inside = row == f.row && col == f.col
	case fieldMeetings:
		inside = m.ins.meet != nil && m.ins.meet.active
	case fieldBody:
		inside = true
	}
	return cur, inside
}

// cycleInsertField (Tab, Shift-Tab) moves the caret to the next field
// (dir > 0) or the previous one — the one it's in, from somewhere
// after a field's start but outside it — wrapping around at either end.
func (m *Model) cycleInsertField(dir int) {
	fs := m.insertFields()
	cur, inside := m.currentInsertField(fs)
	m.cycleFrom(fs, cur, inside, dir)
}

// cycleFromNewDeadline is Tab (dir > 0) or Shift-Tab leaving a new
// deadline's date field empty, its label taken back out: on from where
// that field is in the list.
func (m *Model) cycleFromNewDeadline(dir int) {
	fs := m.insertFields()
	cur := slices.IndexFunc(fs, func(f insertField) bool { return f.kind == fieldNewDeadline })
	m.cycleFrom(fs, cur, true, dir)
}

// cycleFrom moves the caret on from fs[cur] — or from somewhere after
// its start but outside it (!inside) — in direction dir.
func (m *Model) cycleFrom(fs []insertField, cur int, inside bool, dir int) {
	var to int
	switch {
	case dir > 0:
		to = cur + 1
	case inside || cur < 0:
		to = cur - 1
	default:
		to = cur
	}
	to = (to + len(fs)) % len(fs)
	m.enterInsertField(fs[to])
}

// enterInsertField puts the caret on f, the field Tab chose, first
// leaving whatever part of the entry it's on: the tag area, the
// keyword slot, or the meetings line — which goes again, if Tab added
// it and nothing was attached.
func (m *Model) enterInsertField(f insertField) {
	m.ins.statusOnly = false
	m.ins.onKeyword = false
	m.leaveTags()
	if e := m.ins.meet; e != nil && e.active {
		e.active, e.filter = false, ""
		if e.addedLine && len(e.refs) == 0 {
			m.dropAddedMeetingsLine()
		}
	}
	// The fields may have moved: find f again, by kind and number.
	for _, g := range m.insertFields() {
		if g.kind == f.kind && g.nth == f.nth {
			f = g
			break
		}
	}

	b := &m.ins.buf
	b.goal = -1
	switch f.kind {
	case fieldKeyword:
		m.enterKeywordSlot()
	case fieldTitle:
		b.row, b.col = 0, f.col
	case fieldTags:
		m.enterTags(true)
	case fieldPlanning, fieldProperty:
		b.row, b.col = f.row, f.col
	case fieldNewProperty:
		m.openNewProperty()
	case fieldNewDeadline:
		m.openNewDeadline()
	case fieldMeetings:
		m.addMeetingsLine()
		m.enterMeetings(len(m.ins.meet.refs))
	case fieldBody:
		if f.row >= len(b.lines) {
			// Somewhere to type one; a blank line left at the end is
			// dropped when insert mode ends (see applyEditedEntry).
			b.lines = append(b.lines, "")
		}
		b.row, b.col = f.row, 0
	}
}

// dropAddedMeetingsLine takes out a meetings line with nothing on it
// that was added for this session (see addMeetingsLine), and the
// property drawer with it if that was added too and holds nothing else.
func (m *Model) dropAddedMeetingsLine() {
	row := m.meetingsRow()
	e := m.ins.meet
	m.ins.meet = nil
	if row < 0 {
		return
	}
	b := &m.ins.buf
	b.lines = append(b.lines[:row:row], b.lines[row+1:]...)
	if e.addedDrawer && row >= 1 && row < len(b.lines) &&
		strings.TrimSpace(b.lines[row-1]) == ":PROPERTIES:" && strings.TrimSpace(b.lines[row]) == ":END:" {
		b.lines = append(b.lines[:row-1:row-1], b.lines[row+1:]...)
	}
	b.clamp()
}
