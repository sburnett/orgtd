package ui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// mode selects how key presses are interpreted: normal mode browses and
// edits the outline, and every other mode is a prompt or sub-state
// entered from it (the ":" command line, a picker, a confirmation, ...).
// What differs per mode lives in its modeSpec, in modeSpecs below — the key
// handler, how the prompt row is drawn, and any info-buffer sections it
// adds — not in switches scattered around the package.
type mode int

const (
	normalMode mode = iota
	commandMode
	selectMode
	searchMode
	confirmMode
	visualMode
	tagMode
	closingNoteMode
	insertMode

	numModes // not a mode: the number of modes, sizing modeSpecs
)

// modeSpec describes one mode. Only update is required.
//
// To add a mode: add a constant above, write its update function, give it
// an entry in init below, and set whatever of prompt/infoAbove/infoBelow
// it needs. Update dispatches on it, and View and the info buffer pick up
// the rest.
type modeSpec struct {
	// update handles a key press in this mode.
	update func(m Model, msg tea.KeyMsg) (tea.Model, tea.Cmd)

	// prompt renders the command-line row at the bottom of the screen
	// while in this mode (a typed command, a prompt with its input, a
	// banner). Nil means the mode has none, and the row shows only the
	// status message, if there is one.
	prompt func(m *Model) string

	// infoAbove and infoBelow return info-buffer sections this mode adds,
	// already rendered: above the sections shown in every mode (a mode's
	// own candidate list reads best nearest the prompt's context) or below
	// them (see infoBufferLines for the ordering rationale). Nil means
	// none.
	infoAbove func(m *Model) []string
	infoBelow func(m *Model) []string
}

// modeSpecs is indexed by mode. Populated in init rather than as a var
// initializer because the handlers reach Model methods that read it —
// Go rejects that as an initialization cycle.
var modeSpecs [numModes]modeSpec

func init() {
	modeSpecs = [numModes]modeSpec{
		normalMode: {update: Model.updateNormalMode},
		visualMode: {
			update: Model.updateVisualMode,
			prompt: func(m *Model) string {
				line := m.statusStyle().Render(fmt.Sprintf("-- VISUAL LINE -- %d selected  (d: delete, y: yank, R: set status, :run: run with selection, Esc: cancel)", len(m.visualSelectedHeadlines())))
				if m.message != "" {
					line += "  " + m.errorStyle().Render(m.message)
				}
				return line
			},
		},
		commandMode: {
			update: Model.updateCommandMode,
			// Completion matches themselves are in the info buffer (see
			// infoBelow), not appended here.
			prompt: func(m *Model) string {
				line := m.editedLine(":" + m.commandInput)
				if n := len(m.commandSelection); n > 0 {
					line = m.statusStyle().Render(fmt.Sprintf("(%d selected) ", n)) + line
				}
				return line
			},
			infoBelow: func(m *Model) []string {
				if m.commandCompletions == "" {
					return nil
				}
				return m.appendInfoSection(nil, "Matches:", strings.Fields(m.commandCompletions))
			},
		},
		searchMode: {
			update: Model.updateSearchMode,
			prompt: func(m *Model) string {
				prefix := "/"
				if !m.searchForward {
					prefix = "?"
				}
				return m.editedLine(prefix + m.searchQuery)
			},
		},
		selectMode: {
			update: Model.updateSelectMode,
			// The candidate list itself is in the info buffer (see
			// infoAbove), not appended here.
			prompt: func(m *Model) string {
				prefix := " Set status:  "
				if n := len(m.selectModeTargets); n > 0 {
					prefix = fmt.Sprintf(" Set status for %d selected:  ", n)
				}
				if m.selectFilter != "" {
					prefix += "(" + m.selectFilter + ")"
				}
				return prefix
			},
			infoAbove: func(m *Model) []string {
				return m.appendInfoSectionRendered(nil, "Status:", m.statusSelectorLines())
			},
		},
		tagMode: {
			update: Model.updateTagMode,
			prompt: func(m *Model) string {
				return m.editedLine(" Tag (Tab completes, empty cancels; retyping an existing tag removes it): " + m.tagInput)
			},
			infoAbove: func(m *Model) []string {
				if m.tagCompletions == "" {
					return nil
				}
				return m.appendInfoSection(nil, "Tags:", strings.Fields(m.tagCompletions))
			},
		},
		closingNoteMode: {
			update: Model.updateClosingNoteMode,
			// The note itself shows under each entry it's for (see
			// bulkNoteLines).
			prompt: func(m *Model) string {
				n, noun := len(m.bulkNoteTargets()), "entries"
				if n == 1 {
					noun = "entry"
				}
				line := m.statusStyle().Render(fmt.Sprintf("-- CLOSING NOTE for %d %s --  (Enter or Esc when done, empty for none)", n, noun))
				if m.message != "" {
					line += "  " + m.errorStyle().Render(m.message)
				}
				return line
			},
		},
		insertMode: {
			update: Model.updateInsertMode,
			// The status picker's candidates, while the caret is on the
			// keyword slot (see insert_keyword.go), or the workspace's
			// tags the one being typed could be, in the tag area (see
			// insert_tags.go).
			infoAbove: func(m *Model) []string {
				if m.ins.meet != nil && m.ins.meet.active {
					return m.appendInfoSectionRendered(nil, "Meetings:", m.insertMeetingLines())
				}
				if m.ins.inTags {
					return m.appendInfoSectionRendered(nil, "Tags:", m.insertTagLines())
				}
				if m.ins.propKey != nil {
					return m.appendInfoSectionRendered(nil, "Properties:", m.insertPropertyKeyLines())
				}
				if !m.ins.onKeyword {
					return nil
				}
				kw, _ := m.insertKeyword()
				return m.appendInfoSectionRendered(nil, "Status:", m.statusLines(m.statusCandidateIndex(kw)))
			},
			prompt: func(m *Model) string {
				hint := "(Tab: next field, Esc: done, ctrl-g: edit in $EDITOR)"
				if m.ins.date != nil {
					hint = "(date: Enter when done, empty keeps it; Esc: done)"
				} else if m.ins.note != nil {
					hint = "(closing note: Enter or Esc when done, empty for none)"
				} else if m.ins.onKeyword {
					hint = "(keyword: type a shortcut, Backspace/Delete for none, → for the title; Esc: done)"
				} else if e := m.ins.meet; e != nil && e.active && e.idx == len(e.refs) {
					hint = "(meetings: type to filter, ↑/↓ to choose, Enter attaches or detaches; Esc: done)"
				} else if e != nil && e.active {
					hint = "(meeting: Backspace/Delete detaches it, ←/→ for the others; Esc: done)"
				} else if m.ins.propKey != nil {
					hint = "(property name: ↑/↓ to choose, Tab completes, Enter for its value, empty for none; Esc: done)"
				} else if m.ins.inTags {
					hint = "(tags: type to edit this one, ↑/↓ to choose, Enter for a new one, Tab completes or moves on; Esc: done)"
				} else if _, ok := m.onTimestamp(); ok {
					hint = "(date: Enter to change it, Backspace/Delete to remove it; Esc: done)"
				}
				line := m.statusStyle().Render("-- INSERT --  " + hint)
				if m.message != "" {
					line += "  " + m.errorStyle().Render(m.message)
				}
				return line
			},
		},
		confirmMode: {
			update: Model.updateConfirmMode,
			prompt: func(m *Model) string { return m.errorStyle().Render(m.confirmMessage) },
		},
	}
}

// editedLine renders text — a prompt and what's been typed after it —
// followed by the text-input caret and, if one is set, the status message.
// That's the shape of every prompt that takes typed input: a message can
// be set without leaving the mode (a failed Tab completion, an invalid
// date, a no-match incremental search) and has to be visible there, not
// only in the mode-less row.
func (m *Model) editedLine(text string) string {
	line := text + m.caretStyle().Render(" ")
	if m.message != "" {
		line += "  " + m.errorStyle().Render(m.message)
	}
	return line
}
