package ui

import (
	"github.com/sburnett/orgtd/internal/org"
)

// takeCount consumes the pending numeric prefix, defaulting to 1.
func (m *Model) takeCount() int {
	n := m.pendingCount
	m.pendingCount = 0
	if n < 1 {
		return 1
	}
	return n
}

// An entry unfolds in two layers: first its body and children, then its
// property drawer too (see propertiesShown), which stays out of sight
// otherwise. zo and zc open and close one layer at a time; Tab cycles
// through them like org-mode's cycling, closing both at once. Either way
// a folded entry opens next time without its properties again.

// toggleFold ("za"/Tab) is vim's za, with a second layer: on a closed
// fold it opens it, on an open entry with properties to show it shows
// them (see foldOpen), and otherwise it closes the entry whole,
// properties and all (see closeLayers). A count is passed through to
// whichever of the two it picks.
func (m *Model) toggleFold() {
	if h := m.currentHeadline(); h != nil && m.canOpen(h) {
		m.foldOpen()
		return
	}
	m.closeLayers(true)
}

// canOpen reports whether foldOpen has anything to open on h: a fold, or
// properties not yet shown.
func (m *Model) canOpen(h *org.Headline) bool {
	if m.hasFoldableContent(h) && m.isFolded(h) {
		return true
	}
	return m.showsProperties(h) && !m.propertiesShown(h)
}

// foldOpen ("zo") reveals the current headline's own children, one level.
// With a count N, opens N levels: the headline and its descendants down to
// N-1 levels below it. On an entry already open — or with nothing to fold
// but properties — it shows its properties instead.
func (m *Model) foldOpen() {
	n := m.takeCount()
	h := m.currentHeadline()
	if h == nil {
		return
	}
	switch {
	case m.hasFoldableContent(h) && m.isFolded(h):
		openLevels(m.collapsed, h, n)
	case m.showsProperties(h) && !m.propertiesShown(h):
		m.propsShown[h] = true
	default:
		return
	}
	m.rebuildRows()
}

// closeFold folds h, its properties with it.
func (m *Model) closeFold(h *org.Headline) {
	delete(m.propsShown, h)
	if m.hasFoldableContent(h) {
		m.collapsed[h] = true
	}
}

// foldClose ("zc") closes the current headline one layer, mirroring zo:
// an entry showing its properties hides them and stays open, and
// otherwise it hides its own children, one level.
func (m *Model) foldClose() {
	m.closeLayers(false)
}

// closeLayers closes the current headline: whole, properties and all
// (Tab), or else (zc) just its properties, if they're showing. Like vim,
// a headline with nothing open to close (already folded, or with nothing
// to fold) closes its parent instead, whole, moving the cursor there. A
// count N repeats that N times, so it closes the headline and then walks
// up through its ancestors.
func (m *Model) closeLayers(whole bool) {
	for n := m.takeCount(); n > 0; n-- {
		h := m.currentHeadline()
		if h == nil {
			return
		}
		switch {
		case m.propertiesShown(h) && !whole:
			delete(m.propsShown, h)
		case m.propertiesShown(h) || (m.hasFoldableContent(h) && !m.isFolded(h)):
			m.closeFold(h)
		default:
			if h = h.Parent; h == nil {
				return
			}
			m.closeFold(h)
		}
		m.rebuildRows()
		m.cursorToHeadline(h)
	}
}

// cursorToHeadline moves the cursor to h's own row, if it's visible.
func (m *Model) cursorToHeadline(h *org.Headline) {
	for i, r := range m.rows {
		if r.headline == h {
			m.cursor = i
			return
		}
	}
}

// openLevels uncollapses h and, while levels remain, its descendants.
func openLevels(collapsed map[*org.Headline]bool, h *org.Headline, levels int) {
	collapsed[h] = false
	if levels > 1 {
		for _, c := range h.Children {
			openLevels(collapsed, c, levels-1)
		}
	}
}

// subtreeFoldTargets returns the subtrees the recursive fold commands
// (zO/zC/zA) act on: the current headline's own, if it has anything to
// fold or properties to show, or on a file's header row, each of the file's top-level
// headlines that does — the file itself can't be folded, so the
// one-level commands (zo/zc/za) do nothing there.
func (m *Model) subtreeFoldTargets() []*org.Headline {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return nil
	}
	r := m.rows[m.cursor]
	candidates := []*org.Headline{r.headline}
	if r.kind == rowFile {
		candidates = r.file.Headlines
	}
	var targets []*org.Headline
	for _, h := range candidates {
		if h != nil && !m.hiddenAsStaleDone(h) && (m.hasFoldableContent(h) || m.showsProperties(h)) {
			targets = append(targets, h)
		}
	}
	return targets
}

// setSubtreeFolds sets every subtree subtreeFoldTargets returns entirely
// open or closed (see setCollapsedRecursive). Closing hides their
// properties too; opening leaves them hidden, so a whole subtree opens
// without every entry's drawer.
func (m *Model) setSubtreeFolds(targets []*org.Headline, collapsed bool) {
	m.pendingCount = 0
	if len(targets) == 0 {
		return
	}
	for _, h := range targets {
		setCollapsedRecursive(m.collapsed, h, collapsed)
		if collapsed {
			org.Walk([]*org.Headline{h}, func(d *org.Headline) { delete(m.propsShown, d) })
		}
	}
	m.rebuildRows()
}

// foldOpenAll ("zO") reveals the current headline's entire subtree,
// recursively — on a file's row, every one of its headlines' subtrees.
// Like zo, it opens a second layer: once nothing in them is folded, it
// shows every entry's properties too.
func (m *Model) foldOpenAll() {
	targets := m.subtreeFoldTargets()
	if !m.subtreesOpen(targets) {
		m.setSubtreeFolds(targets, false)
		return
	}
	m.pendingCount = 0
	for _, h := range targets {
		m.walkShown(h, func(d *org.Headline) {
			if m.showsProperties(d) {
				m.propsShown[d] = true
			}
		})
	}
	m.rebuildRows()
}

// subtreesOpen reports whether nothing in targets' subtrees is folded,
// leaving out entries hidden as stale DONE ones (see hiddenAsStaleDone).
func (m *Model) subtreesOpen(targets []*org.Headline) bool {
	open := true
	for _, h := range targets {
		m.walkShown(h, func(d *org.Headline) {
			if m.hasFoldableContent(d) && m.isFolded(d) {
				open = false
			}
		})
	}
	return open
}

// walkShown calls f on h and each of its descendants the outline shows
// when they're unfolded: not those hidden as stale DONE entries, nor
// anything under them.
func (m *Model) walkShown(h *org.Headline, f func(*org.Headline)) {
	if m.hiddenAsStaleDone(h) {
		return
	}
	f(h)
	for _, c := range h.Children {
		m.walkShown(c, f)
	}
}

// foldCloseAll ("zC") hides the current headline's entire subtree,
// recursively — every descendant with children is marked collapsed too,
// so a later single-level zo doesn't reveal an inconsistent half-open
// state. On a file's row, it closes every one of its headlines' subtrees.
func (m *Model) foldCloseAll() {
	m.setSubtreeFolds(m.subtreeFoldTargets(), true)
}

// foldToggleAll ("zA") opens the current headline's entire subtree
// recursively if it's currently folded, or closes it entirely
// recursively otherwise. On a file's row, it opens every one of its
// headlines' subtrees if all of them are folded, and closes them all
// otherwise, so the file ends up uniformly one way or the other.
func (m *Model) foldToggleAll() {
	targets := m.subtreeFoldTargets()
	allFolded := true
	for _, h := range targets {
		allFolded = allFolded && m.isFolded(h)
	}
	m.setSubtreeFolds(targets, !allFolded)
}

// setCollapsedRecursive sets collapsed[x] = value for h and every
// descendant of h, leaves included: a leaf can be too wide for one line,
// which makes it foldable too (see overflows).
func setCollapsedRecursive(collapsed map[*org.Headline]bool, h *org.Headline, value bool) {
	collapsed[h] = value
	for _, c := range h.Children {
		setCollapsedRecursive(collapsed, c, value)
	}
}

// foldTarget is an entry the view's fold level applies to (see
// applyFoldLevel), and how deeply its row is nested in the view: 1 for
// a top-level row, one more for each row it's nested under.
type foldTarget struct {
	h     *org.Headline
	depth int
}

// foldTargets returns every entry the current view could show, folds
// or not (see searchRows), with its depth — nil in a view without
// folds. Depth is counted from the rows themselves rather than an
// entry's stars, so a skipped outline level (a "***" right under a
// "*") is no extra step, and an event nested under its record in
// :meeting-tags is one below it. A file or section row starts the
// count over; body lines and the flat rows linked to a :calendar event
// have no fold of their own and don't count. An entry shown twice
// (one event under two records) takes the first.
func (m *Model) foldTargets() []foldTarget {
	if !m.spec().folds {
		return nil
	}
	var targets []foldTarget
	var stack []int // the row levels of the entries enclosing the current one
	seen := make(map[*org.Headline]bool)
	for _, r := range m.searchRows() {
		if r.headline == nil {
			stack = stack[:0]
			continue
		}
		if r.kind == rowBody || r.kind == rowCalendarLinked {
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1] >= r.level {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, r.level)
		if !seen[r.headline] {
			seen[r.headline] = true
			targets = append(targets, foldTarget{h: r.headline, depth: len(stack)})
		}
	}
	return targets
}

// maxFoldLevel is the fold level at which every fold among targets is
// open, vim's deepest nesting: the depth of the deepest entry with
// anything to fold.
func (m *Model) maxFoldLevel(targets []foldTarget) int {
	deepest := 0
	for _, t := range targets {
		if t.depth > deepest && m.hasFoldableContent(t.h) {
			deepest = t.depth
		}
	}
	return deepest
}

// currentFoldLevel is the window's fold level, capped at limit (the
// view's maxFoldLevel): one set in a deeper view means everything open
// here. Never set, it counts as everything open too.
func (m *Model) currentFoldLevel(limit int) int {
	if !m.foldLevelSet || m.foldLevel > limit {
		return limit
	}
	return m.foldLevel
}

// applyFoldLevel sets the window's fold level and folds every entry in
// the view to match, as vim does on changing 'foldlevel': an entry
// deeper than level is closed, any other open, whatever zo/zc did to it
// before. An entry with nothing to fold is left with no fold state at
// all, so one that gains a child later (indented under it, say) shows
// it rather than hiding it at once. Folds being shared, other windows
// showing the same entries follow. The cursor stays on its row, or the
// fold now hiding it.
func (m *Model) applyFoldLevel(targets []foldTarget, level int) {
	if len(targets) == 0 {
		return
	}
	m.foldLevel, m.foldLevelSet = level, true
	for _, t := range targets {
		if t.depth > level {
			delete(m.propsShown, t.h)
		}
		if m.hasFoldableContent(t.h) {
			m.collapsed[t.h] = t.depth > level
		} else {
			delete(m.collapsed, t.h)
		}
	}
	m.rebuildKeepingCursor()
}

// foldMore ("zm") folds one level more: lowers the fold level by one,
// or by a count, but not below zero.
func (m *Model) foldMore() {
	n := m.takeCount()
	targets := m.foldTargets()
	m.applyFoldLevel(targets, max(m.currentFoldLevel(m.maxFoldLevel(targets))-n, 0))
}

// foldLess ("zr") folds one level less: raises the fold level by one, or
// by a count, but not past every fold being open.
func (m *Model) foldLess() {
	n := m.takeCount()
	targets := m.foldTargets()
	limit := m.maxFoldLevel(targets)
	m.applyFoldLevel(targets, min(m.currentFoldLevel(limit)+n, limit))
}

// foldCloseEverything ("zM") sets the fold level to zero, closing every
// fold in the view.
func (m *Model) foldCloseEverything() {
	m.pendingCount = 0
	m.applyFoldLevel(m.foldTargets(), 0)
}

// foldOpenEverything ("zR") sets the fold level to the view's deepest
// nesting, opening every fold in it — long entries' too (see
// overflows). Like zO, it opens a second layer: once nothing in the view
// is folded, it shows every entry's properties too.
func (m *Model) foldOpenEverything() {
	m.pendingCount = 0
	targets := m.foldTargets()
	for _, t := range targets {
		if m.hasFoldableContent(t.h) && m.isFolded(t.h) {
			m.applyFoldLevel(targets, m.maxFoldLevel(targets))
			return
		}
	}
	for _, t := range targets {
		if m.showsProperties(t.h) {
			m.propsShown[t.h] = true
		}
	}
	m.rebuildKeepingCursor()
}
