package ui

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sburnett/orgtd/internal/org"
)

// Insert mode gives every property in an entry's drawer a stop for Tab
// (see insert_fields.go) — the start of its value — and, after them, a
// slot for adding a new one: "gS", or Tab reaching it, adds a line to
// the end of the drawer (and the drawer, if there's none) with the
// caret on its name, ":▌:". Typing there names the property, a
// "Properties:" list below showing the names used anywhere in the
// workspace that it could be — other than ones the entry already has —
// and Tab completing it, as the tags do. Enter (or ":", Space, →, or
// Tab with nothing to complete) moves on to the value, after which the
// line is ordinary text. Leaving the name empty takes the line back
// out, and the drawer too if it was added for it. A name already on
// the entry can still be typed, adding a second line with that name;
// it just isn't offered.

// propertyLineRe matches a property line in the drawer: its name, and
// the colon and whitespace leading up to its value.
var propertyLineRe = regexp.MustCompile(`^\s*:([^\s:]+):\s*`)

// propKeyEdit is the new property line whose name is being typed (see
// above).
type propKeyEdit struct {
	row int    // the line's row in insert mode's buffer
	key string // the name typed so far
	// choice is the name highlighted in the "Properties:" list, chosen
	// with ↑/↓: 1 + its index in propertyKeyMatches, or 0 for none. It's
	// shown in place of the name typed until any other key takes it, as
	// with the tags (see insertSession.tagChoice).
	choice int
	// addedDrawer is whether the drawer was added for this line, so it
	// goes again with it.
	addedDrawer bool
}

// isPropertyKeyRune reports whether r can be part of a property's name:
// anything but whitespace and the colons around it.
func isPropertyKeyRune(r rune) bool {
	return r != ':' && !unicode.IsSpace(r) && !unicode.IsControl(r)
}

// propertyFields lists a Tab stop for each property line in the drawer
// of insert mode's buffer — at the start of its value — and the
// meetings line among them, where it is.
func (m *Model) propertyFields() []insertField {
	lines := m.ins.buf.lines
	start, end, ok := drawerRows(lines)
	if !ok {
		return nil
	}
	var fs []insertField
	n := 0
	for row := start + 1; row < end; row++ {
		line := lines[row]
		if line == meetingsLine && m.ins.meet != nil {
			fs = append(fs, insertField{kind: fieldMeetings, row: row})
			continue
		}
		if k := m.ins.propKey; k != nil && row == k.row {
			continue
		}
		loc := propertyLineRe.FindStringIndex(line)
		if loc == nil {
			continue
		}
		fs = append(fs, insertField{kind: fieldProperty, nth: n, row: row, col: utf8.RuneCountInString(line[:loc[1]])})
		n++
	}
	return fs
}

// startPropertyEdit ("gS") puts the current entry into insert mode with
// the caret on the name of a new property at the end of its drawer
// (see above). A no-op on file rows, and for an entry locked by an
// in-flight :format-links batch.
func (m *Model) startPropertyEdit() {
	h := m.currentHeadline()
	if h == nil || m.refuseIfImmutable(h) {
		return
	}
	m.enterInsertMode(h, nil, caretAtTitle)
	m.openNewProperty()
}

// openNewProperty adds an empty property line to the end of insert
// mode's drawer — adding the drawer too, if there's none — and puts the
// caret on its name.
func (m *Model) openNewProperty() {
	b := &m.ins.buf
	k := &propKeyEdit{}
	if _, end, ok := drawerRows(b.lines); ok {
		k.row = end
		b.lines = slices.Insert(b.lines, end, "")
	} else {
		at := 1
		if at < len(b.lines) && isPlanningLine(b.lines[at]) {
			at++
		}
		b.lines = slices.Insert(b.lines, at, ":PROPERTIES:", "", ":END:")
		k.row, k.addedDrawer = at+1, true
	}
	m.ins.propKey = k
	m.ins.onKeyword = false
	m.setPropertyKey("")
}

// setPropertyKey makes key the new property's name, the caret just
// after it.
func (m *Model) setPropertyKey(key string) {
	k := m.ins.propKey
	k.key = key
	b := &m.ins.buf
	b.lines[k.row] = ":" + key + ": "
	b.row, b.col, b.goal = k.row, 1+utf8.RuneCountInString(key), -1
}

// closePropertyKey is done with the new property's name: with one
// typed, the caret moves on to its value, after which the line is
// ordinary text, and it reports true; with none, the line goes again —
// and the drawer, if it was added for it — the caret at the end of the
// line before.
func (m *Model) closePropertyKey() bool {
	m.takePropertyKeyChoice()
	k := m.ins.propKey
	m.ins.propKey = nil
	b := &m.ins.buf
	if k.key != "" {
		b.row, b.col, b.goal = k.row, len(b.runes(k.row)), -1
		return true
	}
	from, to := k.row, k.row+1
	if k.addedDrawer {
		from, to = k.row-1, k.row+2
	}
	b.lines = slices.Delete(b.lines, from, to)
	b.row = max(0, from-1)
	b.col, b.goal = len(b.runes(b.row)), -1
	b.clamp()
	m.snapOutOfTags()
	return false
}

// cycleFromNewProperty is Tab (dir > 0) or Shift-Tab leaving the new
// property's slot with nothing typed, its line taken back out: on from
// where the slot is in the list.
func (m *Model) cycleFromNewProperty(dir int) {
	fs := m.insertFields()
	cur := slices.IndexFunc(fs, func(f insertField) bool { return f.kind == fieldNewProperty })
	m.cycleFrom(fs, cur, true, dir)
}

// propertyKeyKey handles every key while the new property's name is
// being typed.
func (m Model) propertyKeyKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	k := m.ins.propKey
	// ↑/↓ choose from the list; any other key takes the name chosen, as
	// shown, then acts on it as on one typed.
	choice := k.choice
	switch msg.Type {
	case tea.KeyUp, tea.KeyCtrlP, tea.KeyDown, tea.KeyCtrlN:
	default:
		m.takePropertyKeyChoice()
	}
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC, tea.KeyCtrlG:
		m.closePropertyKey()
		return m.updateInsertMode(msg)
	case tea.KeyTab:
		if m.tabCompletesPropertyKey() {
			break
		}
		if !m.closePropertyKey() {
			m.cycleFromNewProperty(1)
		}
	case tea.KeyShiftTab:
		if m.closePropertyKey() {
			m.cycleInsertField(-1)
		} else {
			m.cycleFromNewProperty(-1)
		}
	case tea.KeyEnter, tea.KeyCtrlJ, tea.KeySpace, tea.KeyRight, tea.KeyCtrlF:
		if k.key != "" {
			m.closePropertyKey()
		}
	case tea.KeyRunes:
		if msg.Alt {
			break
		}
		if !msg.Paste && string(msg.Runes) == ":" {
			if k.key != "" {
				m.closePropertyKey()
			}
			break
		}
		var add strings.Builder
		for _, r := range msg.Runes {
			if isPropertyKeyRune(r) {
				add.WriteRune(r)
			}
		}
		if add.Len() > 0 {
			m.setPropertyKey(k.key + add.String())
		}
	case tea.KeyBackspace, tea.KeyCtrlH:
		switch {
		case msg.Alt:
			m.setPropertyKey("")
		case k.key != "":
			r := []rune(k.key)
			m.setPropertyKey(string(r[:len(r)-1]))
		}
	case tea.KeyCtrlW, tea.KeyCtrlU:
		m.setPropertyKey("")
	case tea.KeyUp, tea.KeyCtrlP:
		k.choice = max(0, choice-1)
	case tea.KeyDown, tea.KeyCtrlN:
		k.choice = min(len(m.propertyKeyMatches()), choice+1)
	}
	// Anything else has nowhere to go.
	return m, nil
}

// workspacePropertyKeys returns every distinct property name used
// anywhere in the workspace, sorted, other than the meeting properties
// the meetings line stands for (see insert_meetings.go).
func (m *Model) workspacePropertyKeys() []string {
	skip := map[string]bool{}
	for _, k := range meetingKinds {
		skip[k.IDsProperty()], skip[k.LinksProperty()] = true, true
	}
	seen := map[string]bool{}
	for _, f := range m.ws.Files {
		org.Walk(f.Headlines, func(h *org.Headline) {
			for _, key := range h.PropertyOrder {
				if !skip[key] {
					seen[key] = true
				}
			}
		})
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// entryPropertyKeys is the names of the properties in insert mode's
// drawer, other than the new one's, upper-cased: org's property names
// ignore case.
func (m *Model) entryPropertyKeys() map[string]bool {
	have := map[string]bool{}
	lines := m.ins.buf.lines
	start, end, ok := drawerRows(lines)
	if !ok {
		return have
	}
	for row := start + 1; row < end; row++ {
		if k := m.ins.propKey; k != nil && row == k.row {
			continue
		}
		if sm := propertyLineRe.FindStringSubmatch(lines[row]); sm != nil {
			have[strings.ToUpper(sm[1])] = true
		}
	}
	return have
}

// propertyKeyMatches returns the workspace's property names that the
// name being typed is the start of, ignoring case, other than ones the
// entry already has — what Tab can complete it to, and what the
// "Properties:" list shows.
func (m *Model) propertyKeyMatches() []string {
	cur := strings.ToUpper(m.ins.propKey.key)
	have := m.entryPropertyKeys()
	var out []string
	for _, key := range m.workspacePropertyKeys() {
		up := strings.ToUpper(key)
		if strings.HasPrefix(up, cur) && up != cur && !have[up] {
			out = append(out, key)
		}
	}
	return out
}

// tabCompletesPropertyKey is Tab on the new property's name: it
// completes it, as tabCompletesTag does a tag — to the one name it
// starts, or as far as several share, staying put if they share no
// more. It reports false, leaving Tab to move on, when there's nothing
// to complete: no name typed, or none it starts.
func (m *Model) tabCompletesPropertyKey() bool {
	cur := m.ins.propKey.key
	if cur == "" {
		return false
	}
	matches := m.propertyKeyMatches()
	switch len(matches) {
	case 0:
		return false
	case 1:
		m.setPropertyKey(matches[0])
	default:
		if common := commonPrefixFold(matches); utf8.RuneCountInString(common) > utf8.RuneCountInString(cur) {
			m.setPropertyKey(common)
		}
	}
	return true
}

// commonPrefixFold is the longest prefix every one of strs shares,
// ignoring case, spelled as the first has it.
func commonPrefixFold(strs []string) string {
	first := []rune(strs[0])
	n := len(first)
	for _, s := range strs[1:] {
		rs := []rune(s)
		i := 0
		for i < n && i < len(rs) && unicode.ToUpper(first[i]) == unicode.ToUpper(rs[i]) {
			i++
		}
		n = i
	}
	return string(first[:n])
}

// chosenPropertyKey is the name chosen from the "Properties:" list with
// ↑/↓, if one is.
func (m *Model) chosenPropertyKey() (string, bool) {
	choice := m.ins.propKey.choice
	if choice <= 0 {
		return "", false
	}
	matches := m.propertyKeyMatches()
	if choice > len(matches) {
		return "", false
	}
	return matches[choice-1], true
}

// takePropertyKeyChoice makes the name chosen from the list, if one is,
// the one typed, as it's already shown (see propertyKeyDisplay).
func (m *Model) takePropertyKeyChoice() {
	key, ok := m.chosenPropertyKey()
	m.ins.propKey.choice = 0
	if ok {
		m.setPropertyKey(key)
	}
}

// propertyKeyDisplay returns the new property's line as drawn, and the
// [c0, c1) runes of it the caret covers: the name, or a blank cell
// between its colons if there's none yet. A name chosen from the list
// shows in place of the one typed.
func (m *Model) propertyKeyDisplay() (rs []rune, c0, c1 int) {
	key := m.ins.propKey.key
	if chosen, ok := m.chosenPropertyKey(); ok {
		key = chosen
	}
	if key == "" {
		key = " "
	}
	rs = []rune(":" + key + ":")
	return rs, 1, 1 + utf8.RuneCountInString(key)
}

// insertPropertyKeyLines is the info buffer's "Properties:" list while
// the new property's name is being typed: the workspace's names it could
// be (see propertyKeyMatches), the one chosen with ↑/↓ in reverse
// video, as insertTagLines draws its list. nil if there are none.
func (m Model) insertPropertyKeyLines() []string {
	matches := m.propertyKeyMatches()
	if len(matches) == 0 {
		return nil
	}
	choice := m.ins.propKey.choice
	lines := make([]string, len(matches))
	for i, key := range matches {
		if i == choice-1 {
			lines[i] = m.cursorStyle().Render(" " + key)
		} else {
			lines[i] = m.panelFgStyle().Background(m.overlayBg()).Render(" " + key)
		}
	}
	return windowPickerLines(lines, max(0, choice-1), maxInfoBufferLines, func(text string) string {
		return m.statusStyle().Background(m.overlayBg()).Render(text)
	})
}
