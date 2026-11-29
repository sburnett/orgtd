package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sburnett/orgtd/internal/meetings"
	"github.com/sburnett/orgtd/internal/org"
)

// Insert mode shows the meetings an entry is attached to (see "gM") as
// one line of its property drawer, in place of the GCAL_*_IDS/_LINKS
// properties that record them — ":MEETINGS: [Standup] [1:1 Alice]" —
// with each meeting a single character, as each tag is. In the buffer
// the line is a placeholder (meetingsLine), with the meetings
// themselves held in insertSession.meet; ordinary editing can't change
// it. Moving onto it puts the caret on one meeting at a time, plus, at
// the end, a slot where typing filters the synced meetings listed below
// ("Meetings:"), ↑/↓ choose one, and Enter attaches it (or detaches it,
// if it's already attached). When insert mode ends, or ctrl-g hands the
// text to $EDITOR, the line becomes the properties again (see
// expandMeetings).

// meetingsLine stands in for the meetings line in insert mode's buffer.
// It's a property line so that anything that parses and re-renders the
// buffer meanwhile (choosing a keyword, say) keeps it where it is; the
// private-use character keeps it from matching anything typed.
const meetingsLine = ":ORGTD_MEETINGS: "

// meetingsLabel is what the meetings line is drawn starting with.
const meetingsLabel = ":MEETINGS: "

// meetingKinds is the order the properties are written in.
var meetingKinds = []meetings.Kind{meetings.Recurring, meetings.OneOff}

// meetingRef is one meeting an entry is attached to: its ID, and the
// title/link snapshot recorded with it, if there is one.
type meetingRef struct {
	kind meetings.Kind
	id   string
	link *org.Link
}

// meetingsEdit is insert mode's meetings line (see above).
type meetingsEdit struct {
	refs []meetingRef
	// orphans are links with no ID at their index — only from a
	// hand-edited property — kept as they are.
	orphans map[meetings.Kind][]org.Link

	// raw is the properties the line replaced, as they were, and rows
	// where each was, put back as they were if refs never changed.
	raw     []string
	rows    []int
	changed bool

	// addedLine and addedDrawer are whether "gM" added the line, and
	// the property drawer around it, to an entry that had neither, so
	// they can go again if nothing's attached.
	addedLine, addedDrawer bool

	// active is whether the caret is on the line, on refs[idx], or on
	// the slot after them if idx is len(refs).
	active bool
	idx    int

	// filter is what's typed in the slot, candidates every synced
	// meeting (computed once, when the caret first reaches the line, so
	// the list doesn't shift while choosing), and hl which of those
	// matching filter is highlighted.
	filter     string
	candidates []meetings.Meeting
	hl         int

	// oneShot marks a "gM" session (see startMeetingEdit): choosing a
	// meeting ends insert mode. Leaving the line makes it an ordinary
	// edit.
	oneShot bool
}

// meetingProps reports whether line is one of the properties the
// meetings line stands for, and which.
func meetingProps(line string) (kind meetings.Kind, links bool, value string, ok bool) {
	for _, k := range meetingKinds {
		for _, p := range []string{k.IDsProperty(), k.LinksProperty()} {
			if v, found := strings.CutPrefix(line, ":"+p+":"); found {
				return k, p == k.LinksProperty(), strings.TrimSpace(v), true
			}
		}
	}
	return 0, false, "", false
}

// drawerRows finds the property drawer in lines, an entry's edit text:
// the rows of its :PROPERTIES: and :END: lines. ok is false if it has
// none.
func drawerRows(lines []string) (start, end int, ok bool) {
	i := 1
	if i < len(lines) && isPlanningLine(lines[i]) {
		i++
	}
	if i >= len(lines) || strings.TrimSpace(lines[i]) != ":PROPERTIES:" {
		return 0, 0, false
	}
	for j := i + 1; j < len(lines); j++ {
		if strings.TrimSpace(lines[j]) == ":END:" {
			return i, j, true
		}
	}
	return 0, 0, false
}

// collapseMeetings replaces the meeting properties in insert mode's
// buffer with the meetings line, at the first one's place. A no-op for
// an entry attached to no meetings.
func (m *Model) collapseMeetings() {
	b := &m.ins.buf
	start, end, ok := drawerRows(b.lines)
	if !ok {
		return
	}
	ids := map[meetings.Kind][]string{}
	links := map[meetings.Kind][]org.Link{}
	e := &meetingsEdit{orphans: map[meetings.Kind][]org.Link{}}
	var kept []string
	for i, line := range b.lines {
		kind, isLinks, value, found := meetingProps(line)
		if !found || i <= start || i >= end {
			kept = append(kept, line)
			continue
		}
		if len(e.raw) == 0 {
			kept = append(kept, meetingsLine)
		}
		e.raw = append(e.raw, line)
		e.rows = append(e.rows, i)
		if isLinks {
			links[kind] = append(links[kind], org.ParseLinks(value)...)
		} else {
			ids[kind] = append(ids[kind], strings.Fields(value)...)
		}
	}
	if len(e.raw) == 0 {
		return
	}
	for _, k := range meetingKinds {
		for i, id := range ids[k] {
			r := meetingRef{kind: k, id: id}
			if i < len(links[k]) {
				l := links[k][i]
				r.link = &l
			}
			e.refs = append(e.refs, r)
		}
		if len(links[k]) > len(ids[k]) {
			e.orphans[k] = links[k][len(ids[k]):]
		}
	}
	b.lines = kept
	if b.row >= len(kept) {
		b.row = len(kept) - 1
	}
	m.ins.meet = e
}

// meetingsRow is the row of the meetings line in insert mode's buffer,
// or -1 if there isn't one.
func (m *Model) meetingsRow() int {
	if m.ins.meet == nil {
		return -1
	}
	return slices.Index(m.ins.buf.lines, meetingsLine)
}

// addMeetingsLine gives an entry with no meetings line one, at the end
// of its property drawer — adding the drawer too, if it has none.
func (m *Model) addMeetingsLine() {
	if m.ins.meet != nil {
		return
	}
	e := &meetingsEdit{orphans: map[meetings.Kind][]org.Link{}, addedLine: true}
	b := &m.ins.buf
	var at int
	var insert []string
	if _, end, ok := drawerRows(b.lines); ok {
		at, insert = end, []string{meetingsLine}
	} else {
		at = 1
		if at < len(b.lines) && isPlanningLine(b.lines[at]) {
			at++
		}
		insert = []string{":PROPERTIES:", meetingsLine, ":END:"}
		e.addedDrawer = true
	}
	b.lines = slices.Insert(b.lines, at, insert...)
	if b.row >= at {
		b.row += len(insert)
	}
	m.ins.meet = e
}

// expandMeetings puts the meeting properties back in place of the
// meetings line: as they were, if no meeting was attached or detached,
// or else written from the meetings now on the line — dropping the
// line, and a drawer "gM" added for it, if none are.
func (m *Model) expandMeetings() {
	e := m.ins.meet
	row := m.meetingsRow()
	m.ins.meet = nil
	if e == nil || row < 0 {
		return
	}
	b := &m.ins.buf
	b.lines = slices.Delete(b.lines, row, row+1)
	_, end, drawer := drawerRows(b.lines)

	if !e.changed {
		for i, line := range e.raw {
			at := row + e.rows[i] - e.rows[0]
			if drawer && at > end {
				at = end
			}
			at = min(at, len(b.lines))
			b.lines = slices.Insert(b.lines, at, line)
			end++
		}
		if e.addedDrawer && drawer {
			b.lines = slices.Delete(b.lines, end-1, end+1)
		}
		b.clamp()
		return
	}

	var lines []string
	for _, k := range meetingKinds {
		var ids []string
		var links []org.Link
		for _, r := range e.refs {
			if r.kind != k {
				continue
			}
			ids = append(ids, r.id)
			if r.link != nil {
				links = append(links, *r.link)
			}
		}
		links = append(links, e.orphans[k]...)
		if len(ids) > 0 {
			lines = append(lines, ":"+k.IDsProperty()+": "+strings.Join(ids, " "))
		}
		if len(links) > 0 {
			lines = append(lines, ":"+k.LinksProperty()+": "+org.FormatLinks(links))
		}
	}
	b.lines = slices.Insert(b.lines, row, lines...)
	if len(lines) == 0 && e.addedDrawer && drawer && end == row && row >= 1 && strings.TrimSpace(b.lines[row-1]) == ":PROPERTIES:" {
		// The drawer "gM" added is empty again: take it out.
		b.lines = slices.Delete(b.lines, row-1, row+1)
	}
	b.clamp()
}

// startMeetingEdit ("gM") puts the current entry into insert mode with
// the caret on the empty slot at the end of its meetings line (see
// above) — adding the line if it has none — listing every distinct
// recurring series or one-off event :sync-calendar currently has synced
// (see meetings.Index.Candidates), the one most likely meant
// highlighted. Choosing one with Enter attaches it, or detaches it if
// it's already attached, straight away (see applyMeetingDirectly),
// ending insert mode; Esc ends it with no change, and moving off the
// line carries on as an ordinary edit. A no-op (with a status message) if the entry is locked by an
// in-flight :format-links batch, or nothing's synced at all.
func (m *Model) startMeetingEdit() {
	h := m.currentHeadline()
	if h == nil || m.refuseIfImmutable(h) {
		return
	}
	if len(m.meetingIndex().Candidates(m.now())) == 0 {
		m.message = "No calendar meetings synced yet (see :sync-calendar)"
		return
	}
	m.enterInsertMode(h, nil, caretAtTitle)
	m.addMeetingsLine()
	m.enterMeetings(len(m.ins.meet.refs))
	m.ins.meet.oneShot = true
}

// enterMeetings moves the caret onto the meetings line, at refs[idx] or
// the slot after them.
func (m *Model) enterMeetings(idx int) {
	e := m.ins.meet
	if e.candidates == nil {
		now := m.now()
		e.candidates = m.meetingIndex().Candidates(now)
		e.hl = meetings.DefaultIndex(e.candidates, now)
	}
	e.active, e.idx = true, idx
	m.ins.onKeyword = false
	b := &m.ins.buf
	b.row, b.col, b.goal = m.meetingsRow(), 0, -1
}

// leaveMeetings moves the caret off the meetings line: to the end of the
// line above it (dir < 0) or the start of the line below.
func (m *Model) leaveMeetings(dir int) {
	e := m.ins.meet
	e.active, e.oneShot, e.filter = false, false, ""
	b := &m.ins.buf
	row := m.meetingsRow()
	if dir < 0 {
		b.row = row - 1
		b.col = len(b.runes(b.row))
	} else {
		b.row, b.col = min(row+1, len(b.lines)-1), 0
	}
	b.goal = -1
	m.snapOutOfKeyword()
	m.snapOutOfTags()
}

// snapIntoMeetings keeps the caret off the meetings line's placeholder
// text: a move that lands on it from above or below lands on the first
// or last meeting on it instead, or, with none, carries on past it.
func (m *Model) snapIntoMeetings(fromRow int) {
	e := m.ins.meet
	if e == nil || e.active {
		return
	}
	row := m.meetingsRow()
	if m.ins.buf.row != row {
		return
	}
	switch {
	case len(e.refs) > 0 && fromRow > row:
		m.enterMeetings(len(e.refs) - 1)
	case len(e.refs) > 0:
		m.enterMeetings(0)
	case fromRow > row:
		m.leaveMeetings(-1)
	default:
		m.leaveMeetings(1)
	}
}

// meetingsIntact reports whether the meetings line, if insert mode has
// one, is still in the buffer exactly once — what ordinary editing must
// leave it (see updateInsertMode).
func (m *Model) meetingsIntact() bool {
	if m.ins.meet == nil {
		return true
	}
	n := 0
	for _, line := range m.ins.buf.lines {
		if strings.Contains(line, "") {
			if line != meetingsLine {
				return false
			}
			n++
		}
	}
	return n == 1
}

// meetingMatches is the synced meetings the slot's filter matches, and
// the index of the highlighted one among them (clamped), -1 if none.
func (m *Model) meetingMatches() ([]meetings.Meeting, int) {
	e := m.ins.meet
	matches := meetings.Filter(e.candidates, e.filter)
	if len(matches) == 0 {
		return nil, -1
	}
	return matches, max(0, min(e.hl, len(matches)-1))
}

// refIndex is where c is among the meetings on the line, or -1.
func (e *meetingsEdit) refIndex(c meetings.Meeting) int {
	return slices.IndexFunc(e.refs, func(r meetingRef) bool { return r.kind == c.Kind && r.id == c.ID })
}

// highlightedMeeting is the meeting Enter on the slot would toggle, or
// false, with a message saying so, if the filter matches none.
func (m *Model) highlightedMeeting() (meetings.Meeting, bool) {
	matches, i := m.meetingMatches()
	if i < 0 {
		m.message = fmt.Sprintf("No meeting matches %q", m.ins.meet.filter)
		return meetings.Meeting{}, false
	}
	return matches[i], true
}

// toggleMeeting attaches c, or detaches it if it's already on the line,
// and clears the filter.
func (m *Model) toggleMeeting(c meetings.Meeting) {
	e := m.ins.meet
	if j := e.refIndex(c); j >= 0 {
		e.refs = slices.Delete(e.refs, j, j+1)
	} else {
		r := meetingRef{kind: c.Kind, id: c.ID}
		if c.Link != "" {
			r.link = &org.Link{URL: c.Link, Description: c.Title}
		}
		e.refs = append(e.refs, r)
	}
	e.changed = true
	e.filter, e.hl = "", 0
	e.idx = len(e.refs)
}

// applyMeetingDirectly ends a "gM" session (see startMeetingEdit),
// toggling c on the entry itself, as "r" applies its state (see
// applyStatusDirectly) — not through the edit text — so it's one undo
// step of its own, touching only the meeting properties.
func (m *Model) applyMeetingDirectly(c meetings.Meeting) {
	target := m.ins.target
	m.mode = normalMode
	m.ins = insertSession{}
	m.pushUndo(m.buildMeetingAttachAction(target, c))
	m.ensureVisible()
}

// removeMeeting detaches the meeting under the caret.
func (m *Model) removeMeeting() {
	e := m.ins.meet
	if e.idx >= len(e.refs) {
		return
	}
	e.refs = slices.Delete(e.refs, e.idx, e.idx+1)
	e.changed = true
}

// insertMeetingsKey handles every key while the caret is on the meetings
// line, reporting false off it.
func (m *Model) insertMeetingsKey(msg tea.KeyMsg) bool {
	e := m.ins.meet
	if e == nil || !e.active {
		return false
	}
	onSlot := e.idx == len(e.refs)
	switch msg.Type {
	case tea.KeyRunes, tea.KeySpace:
		if msg.Alt {
			break
		}
		text := " "
		if msg.Type == tea.KeyRunes {
			text = strings.ReplaceAll(typedText(msg.Runes), "\n", " ")
		}
		e.idx = len(e.refs)
		e.filter += text
		e.hl = 0
	case tea.KeyBackspace, tea.KeyCtrlH:
		switch {
		case !onSlot:
			m.removeMeeting()
		case e.filter != "":
			r := []rune(e.filter)
			e.filter = string(r[:len(r)-1])
			e.hl = 0
		case e.idx > 0:
			e.idx--
		}
	case tea.KeyCtrlW, tea.KeyCtrlU:
		e.filter, e.hl = "", 0
	case tea.KeyDelete, tea.KeyCtrlD:
		m.removeMeeting()
	case tea.KeyEnter:
		if !onSlot {
			e.idx = len(e.refs)
			break
		}
		c, ok := m.highlightedMeeting()
		switch {
		case !ok:
		case e.oneShot:
			m.applyMeetingDirectly(c)
		default:
			m.toggleMeeting(c)
		}
	case tea.KeyUp, tea.KeyCtrlP, tea.KeyDown, tea.KeyCtrlN:
		up := msg.Type == tea.KeyUp || msg.Type == tea.KeyCtrlP
		if !onSlot {
			m.leaveMeetings(map[bool]int{true: -1, false: 1}[up])
			break
		}
		matches, i := m.meetingMatches()
		if i < 0 {
			break
		}
		if up {
			e.hl = max(0, i-1)
		} else {
			e.hl = min(len(matches)-1, i+1)
		}
	case tea.KeyLeft, tea.KeyCtrlB, tea.KeyCtrlLeft:
		if e.idx == 0 {
			m.leaveMeetings(-1)
		} else {
			e.idx--
		}
	case tea.KeyRight, tea.KeyCtrlF, tea.KeyCtrlRight:
		if onSlot {
			m.leaveMeetings(1)
		} else {
			e.idx++
		}
	case tea.KeyHome, tea.KeyCtrlA:
		e.idx = 0
	case tea.KeyEnd, tea.KeyCtrlE:
		e.idx = len(e.refs)
	}
	return true
}

// meetingName is what the meetings line calls r: its recorded title,
// else the synced meeting's, else its ID.
func (m *Model) meetingName(r meetingRef) string {
	if r.link != nil && r.link.Description != "" {
		return r.link.Description
	}
	if title, _, _, _, ok := m.meetingIndex().EventByProperty(r.kind.IDProperty(), r.id); ok && title != "" {
		return title
	}
	return r.id
}

// meetingsDisplay returns the meetings line as drawn — the label, each
// meeting in brackets, and, with the caret on the line, the slot — and
// the [c0, c1) runes of it the caret covers, -1 if it's elsewhere.
func (m *Model) meetingsDisplay() (rs []rune, c0, c1 int) {
	e := m.ins.meet
	c0, c1 = -1, -1
	rs = []rune(meetingsLabel)
	add := func(i int, name string) {
		if i > 0 {
			rs = append(rs, ' ')
		}
		rs = append(rs, '[')
		if e.active && i == e.idx {
			c0 = len(rs)
			if name == "" {
				name = " "
			}
			c1 = c0 + utf8.RuneCountInString(name)
		}
		rs = append(rs, []rune(name)...)
		rs = append(rs, ']')
	}
	for i, r := range e.refs {
		add(i, m.meetingName(r))
	}
	if e.active {
		add(len(e.refs), e.filter)
	}
	return rs, c0, c1
}

// insertMeetingLines is the info buffer's "Meetings:" list while the
// caret is on the meetings line's slot: every synced meeting its filter
// matches, in chronological order — date and time first, so they line
// up, then the title, and "(attached)" for one on the line — the
// highlighted one in reverse video. nil if none match.
func (m Model) insertMeetingLines() []string {
	e := m.ins.meet
	if e == nil || !e.active || e.idx != len(e.refs) {
		return nil
	}
	matches, idx := m.meetingMatches()
	if idx < 0 {
		return nil
	}
	lines := make([]string, len(matches))
	for i, c := range matches {
		text := c.When.Local().Format("2006-01-02 Mon 15:04") + "  " + c.Title
		if e.refIndex(c) >= 0 {
			text += "  (attached)"
		}
		if i == idx {
			lines[i] = m.cursorStyle().Render(" " + text)
		} else {
			lines[i] = bgSpan(m.overlayBg(), " "+text)
		}
	}
	return windowPickerLines(lines, idx, maxInfoBufferLines, func(text string) string {
		return m.statusStyle().Background(m.overlayBg()).Render(text)
	})
}

// buildMeetingAttachAction builds the undoAction toggling c on or off
// h's ids/links property pair — GCAL_RECURRING_EVENT_IDS/
// GCAL_RECURRING_EVENT_LINKS for a recurring series, GCAL_EVENT_IDS/
// GCAL_EVENT_LINKS for a one-off event, per c.Kind (adding both if c
// isn't yet attached, removing both if it is — see meetings.Meeting.IsAttachedTo),
// without applying or pushing it yet (see pushUndo). The two properties
// are kept index-aligned: attaching appends c's ID and (if c has a
// link) its "[[url][title]]" link to the end of each; detaching removes
// whichever ID matched, and the link at that same index, if one exists
// there (gracefully doing nothing to the links list if the two have
// drifted out of alignment — e.g. a link-less candidate was attached,
// or either property was hand-edited — rather than risk removing the
// wrong entry).
func (m *Model) buildMeetingAttachAction(h *org.Headline, c meetings.Meeting) undoAction {
	idsProp, linksProp := c.Kind.IDsProperty(), c.Kind.LinksProperty()
	oldIDsRaw, hadIDs := h.Properties[idsProp]
	oldLinksRaw, hadLinks := h.Properties[linksProp]

	ids := strings.Fields(oldIDsRaw)
	links := org.ParseLinks(oldLinksRaw)

	if idx := slices.Index(ids, c.ID); idx >= 0 {
		ids = append(ids[:idx], ids[idx+1:]...)
		if idx < len(links) {
			links = append(links[:idx], links[idx+1:]...)
		}
	} else {
		ids = append(ids, c.ID)
		if c.Link != "" {
			links = append(links, org.Link{URL: c.Link, Description: c.Title})
		}
	}

	return &meetingAttachAction{
		h:                h,
		f:                m.ws.FileOf(h),
		idsProp:          idsProp,
		linksProp:        linksProp,
		hadIDsProperty:   hadIDs,
		oldIDs:           oldIDsRaw,
		newIDs:           strings.Join(ids, " "),
		hadLinksProperty: hadLinks,
		oldLinks:         oldLinksRaw,
		newLinks:         org.FormatLinks(links),
	}
}

// windowPickerLines trims lines to at most limit rows, keeping the one at
// idx visible so the picker scrolls with the selection instead of the
// info buffer cutting off everything past its cap. Hidden rows before and
// after the window collapse into "...N earlier"/"...N more" summary rows,
// which count toward limit.
func windowPickerLines(lines []string, idx, limit int, summary func(string) string) []string {
	if len(lines) <= limit {
		return lines
	}
	size := limit - 2 // room for both summaries
	start := idx - size/2
	if start < 0 {
		start = 0
	}
	if start > len(lines)-size {
		start = len(lines) - size
	}
	end := start + size
	// Only one summary row is needed at either end, so reclaim the spare row.
	if start == 0 {
		end++
	} else if end == len(lines) {
		start--
	}
	out := make([]string, 0, limit)
	if start > 0 {
		out = append(out, summary(fmt.Sprintf("  ...%d earlier", start)))
	}
	out = append(out, lines[start:end]...)
	if end < len(lines) {
		out = append(out, summary(fmt.Sprintf("  ...and %d more", len(lines)-end)))
	}
	return out
}
