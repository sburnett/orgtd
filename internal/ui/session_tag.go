package ui

import (
	"slices"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/sburnett/orgtd/internal/org"
)

// The properties scripts/claude_entry.py and scripts/agy_entry.py save an
// entry's Claude Code session ID and Antigravity CLI conversation ID in,
// so running them there again resumes that conversation.
const (
	claudeSessionProperty = "CLAUDE_SESSION"
	agySessionProperty    = "AGY_SESSION"
)

// sessionTag is the tag generated on an entry with an agent's session:
// shown when the entry has a non-blank property, as icon, drawn in color.
type sessionTag struct {
	property, icon, color string
}

// sessionTags is every agent's session tag, in the order they're
// appended to an entry's tags.
func (m Model) sessionTags() []sessionTag {
	return []sessionTag{
		{claudeSessionProperty, orDefault(m.cfg.Icons.ClaudeIcon, defaultClaudeIcon), orDefault(m.cfg.Icons.ClaudeColor, defaultClaudeColor)},
		{agySessionProperty, orDefault(m.cfg.Icons.AgyIcon, defaultAgyIcon), orDefault(m.cfg.Icons.AgyColor, defaultAgyColor)},
	}
}

// entrySessionTags is the session tags h has — one for each agent whose
// session property it has.
func (m Model) entrySessionTags(h *org.Headline) []sessionTag {
	if h == nil || len(h.Properties) == 0 {
		return nil
	}
	var out []sessionTag
	for _, t := range m.sessionTags() {
		if strings.TrimSpace(h.Properties[t.property]) != "" {
			out = append(out, t)
		}
	}
	return out
}

// displayTags is tags — h's own, or a calendar event's union (see
// calendarDisplayTags) — as a row shows them: with a session tag (see
// sessionTags) appended for each agent session h has. They're
// generated, never stored in h.Tags, so insert mode, which edits the
// headline's own text, doesn't show them, and tag completion doesn't
// offer them. tags itself is never modified.
func (m Model) displayTags(h *org.Headline, tags []string) []string {
	out := tags
	for _, t := range m.entrySessionTags(h) {
		if !slices.Contains(out, t.icon) {
			out = append(slices.Clip(out), t.icon)
		}
	}
	return out
}

// renderTagText styles s, some or all of a row's ":tag1:tag2:" text, with
// base, highlighting query's matches (see highlightMatches) — except for
// h's session tags, each drawn in its own color so it reads as
// generated, with decorate applied (the row's fading and background).
// Only an entry with a session can have one, so h without one skips the
// search for them.
func (m Model) renderTagText(h *org.Headline, s, query string, base lipgloss.Style, decorate func(lipgloss.Style) lipgloss.Style) string {
	tags := m.entrySessionTags(h)
	if len(tags) == 0 {
		return m.highlightMatches(s, query, base)
	}
	var b strings.Builder
	for s != "" {
		// The earliest of h's session tags left in s.
		at, next := -1, sessionTag{}
		for _, t := range tags {
			if i := strings.Index(s, t.icon); i >= 0 && (at < 0 || i < at) {
				at, next = i, t
			}
		}
		if at < 0 {
			b.WriteString(m.highlightMatches(s, query, base))
			break
		}
		if at > 0 {
			b.WriteString(m.highlightMatches(s[:at], query, base))
		}
		b.WriteString(decorate(lipgloss.NewStyle().Foreground(lipgloss.Color(next.color))).Render(next.icon))
		s = s[at+len(next.icon):]
	}
	return b.String()
}
