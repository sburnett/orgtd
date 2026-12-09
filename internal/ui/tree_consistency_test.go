package ui

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/sburnett/orgtd/internal/org"
)

// assertTreeConsistent fails if any headline's Parent disagrees with the
// list it actually sits in, if a headline sits in two places, or if a
// row's headline can't be Located — any of which makes dd and << act on
// a detached copy, silently.
func assertTreeConsistent(t *testing.T, m Model, when string) bool {
	t.Helper()
	ok := true
	seen := map[*org.Headline]bool{}
	var check func(parent *org.Headline, list []*org.Headline)
	check = func(parent *org.Headline, list []*org.Headline) {
		for _, h := range list {
			if seen[h] {
				t.Errorf("%s: %q is in the tree twice", when, h.Title)
				ok = false
			}
			seen[h] = true
			if h.Parent != parent {
				t.Errorf("%s: %q sits under %s but its Parent is %s", when, h.Title, titleOf(parent), titleOf(h.Parent))
				ok = false
			}
			check(h, h.Children)
		}
	}
	for _, f := range m.ws.Files {
		check(nil, f.Headlines)
	}
	for i, r := range m.rows {
		if r.headline == nil {
			continue
		}
		if !seen[r.headline] {
			t.Errorf("%s: row %d (%q) isn't in the workspace", when, i, r.headline.Title)
			ok = false
		} else if _, _, idx := m.ws.Locate(r.headline); idx < 0 {
			t.Errorf("%s: row %d (%q) can't be Located", when, i, r.headline.Title)
			ok = false
		}
	}
	return ok
}

func titleOf(h *org.Headline) string {
	if h == nil {
		return "<top>"
	}
	return h.Title
}

// findInTree returns the headline titled title in the workspace, or nil.
func findInTree(m Model, title string) *org.Headline {
	var found *org.Headline
	for _, f := range m.ws.Files {
		org.Walk(f.Headlines, func(h *org.Headline) {
			if h.Title == title {
				found = h
			}
		})
	}
	return found
}

// Undoing an `i` edit of an entry with children put the original entry
// back but left its children's Parent on the discarded edited copy, so
// dd and << on a child acted on that copy: nothing changed on screen and
// no message said why, until a restart re-parsed the file.
func TestUndoTitleEditKeepsChildrenAttached(t *testing.T) {
	m := newSizedModel(t, 120, 40)
	m.cursor = findRow(t, m, "Quarterly planning")
	for _, k := range []string{"i", "z", "esc"} {
		m = sendKey(m, k)
	}
	assertTreeConsistent(t, m, "after editing the title")
	m = sendKey(m, "u")
	assertTreeConsistent(t, m, "after undoing the edit")
	m = sendKey(m, "ctrl+r")
	assertTreeConsistent(t, m, "after redoing the edit")
	m = sendKey(m, "u")

	m.cursor = findRow(t, m, "Draft the Q4 goals doc")
	m = sendKey(sendKey(m, "<"), "<")
	if h := findInTree(m, "Draft the Q4 goals doc"); h == nil || h.Parent != nil {
		t.Errorf("<< didn't promote the child (message %q)", m.message)
	}
	m.cursor = findRow(t, m, "Get budget numbers from finance")
	m = sendKey(sendKey(m, "d"), "d")
	if findInTree(m, "Get budget numbers from finance") != nil {
		t.Errorf("dd didn't delete the child (message %q)", m.message)
	}
}

// If the tree does go inconsistent, dd, << and >> say so rather than
// silently doing nothing.
func TestStructuralEditsReportALostEntry(t *testing.T) {
	for _, keys := range [][]string{{"d", "d"}, {"<", "<"}, {">", ">"}} {
		m := newSizedModel(t, 120, 40)
		m.cursor = findRow(t, m, "Get budget numbers from finance")
		h := m.currentHeadline()
		// As the undo bug left it: a detached copy of the real parent,
		// itself pointing up into the tree, still lists h.
		real := h.Parent
		h.Parent = &org.Headline{Title: real.Title, Parent: real.Parent, Children: real.Children}
		for _, k := range keys {
			m = sendKey(m, k)
		}
		if m.message != lostEntryMessage {
			t.Errorf("%s on a lost entry: message %q, want %q", strings.Join(keys, ""), m.message, lostEntryMessage)
		}
	}
}

// Random edits must never leave the tree inconsistent.
func TestRandomEditsKeepTreeConsistent(t *testing.T) {
	seqs := [][]string{
		{"j"}, {"j"}, {"j"}, {"k"}, {"k"}, {"h"}, {"l"},
		{"d", "d"}, {"d", "d"}, {"y", "y"}, {"p"}, {"P"},
		{">", ">"}, {"<", "<"}, {">", ">"}, {"<", "<"},
		{"u"}, {"u"}, {"ctrl+r"},
		{"tab"}, {"z", "c"}, {"z", "o"}, {"z", "C"}, {"z", "O"},
		{"V", "j", "d"}, {"V", "j", "y"}, {"V", "j", ">"}, {"V", "k", "<"},
		{"3", "d", "d"}, {"2", "y", "y"},
		{"g", "g"}, {"G"},
		{"o", "x", "esc"}, {"O", "y", "esc"}, {"o", "esc"}, {"i", "z", "esc"},
		{"r", "d"}, {"r", "t"}, {"r", "n"}, {"V", "j", "r", "d"},
	}
	for seed := int64(1); seed <= 200; seed++ {
		r := rand.New(rand.NewSource(seed))
		m := newSizedModel(t, 120, 40)
		var history []string
		for step := 0; step < 60; step++ {
			seq := seqs[r.Intn(len(seqs))]
			history = append(history, strings.Join(seq, ""))
			for _, k := range seq {
				m = sendKey(m, k)
			}
			for i := 0; i < 3 && m.mode != normalMode; i++ {
				m = sendKey(m, "esc")
			}
			if !assertTreeConsistent(t, m, fmt.Sprintf("seed %d after %v", seed, history)) {
				return
			}
		}
	}
}
