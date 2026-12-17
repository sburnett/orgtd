// Package ui implements orgtd's Bubble Tea application: a scrollable,
// foldable outline over every org file in a workspace, with in-memory
// editing (written to disk only on :w), derived views (agenda, calendar,
// tags, review, ...), and background commands (calendar sync, link
// formatting, :run). Nearly all behavior lives here, centered on
// Model; see DESIGN.md §4-§5 for the runtime model and file layout.
package ui

import (
	"regexp"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sburnett/orgtd/internal/config"
	"github.com/sburnett/orgtd/internal/execlog"
	"github.com/sburnett/orgtd/internal/extprog"
	"github.com/sburnett/orgtd/internal/org"
	"github.com/sburnett/orgtd/internal/workspace"
)

// Model is the Bubble Tea model for the viewer.
type Model struct {
	ws *workspace.Workspace

	// git is the repository files are saved to (see gitsave.go).
	git *gitState

	collapsed map[*org.Headline]bool
	// propsShown holds the unfolded entries showing their property
	// drawer, a second layer of unfolding (see propertiesShown).
	propsShown     map[*org.Headline]bool
	dirty          map[*org.File]bool     // derived from history; see recomputeDirty
	dirtyHeadlines map[*org.Headline]bool // derived from history; see recomputeDirty

	// history is the undo stack and each file's save point (see
	// undo_history.go).
	history undoHistory

	// openedNew holds the files ":edit" created in memory (see editFile),
	// until they're saved or dropped again (see dropUntouchedNewFiles).
	openedNew map[*org.File]bool

	// window is the active window's own state — its view, rows, cursor
	// and scroll position, and jump list — embedded so that code reading
	// m.cursor or m.rows works on whichever window is active. See
	// windows.go for the others, parked in layout.
	window

	// rowsGen counts row builds across every window (see buildRows). A
	// build follows every change to anything rows are built from, so a
	// window whose builtGen is still rowsGen has nothing new to show,
	// and syncWindows can leave it alone.
	rowsGen uint64

	// layout is the window layout tree (see layoutNode) and activeWin
	// the leaf whose state is embedded above; prevWin is the leaf that
	// was active before it, for "ctrl-w p". All nil while there's just
	// the one window (no :split yet, or every other one closed), so a
	// model that's never split renders exactly as it always has.
	layout, activeWin, prevWin *layoutNode

	// fixedPane, when set, is the pane the embedded window is being
	// refreshed or drawn into right now, with the screen's geometry
	// already worked out — see withWindow and paneLines. Nil otherwise,
	// meaning the active window's pane, computed on demand.
	fixedPane *pane

	width, height int // the terminal's size

	// chord is the first key of a two-key command typed so far — "g", "d",
	// "y", "z", ">", "<", or (for the mark commands) "m" or "'" — waiting
	// for its second key; "" if none is. Set when such a key is pressed on
	// its own, consumed by the very next key whatever it is (see runKey).
	chord string

	namedRegisters  map[rune][]*org.Headline // the writable a-z registers ("ayy, "add, ...), pasted by "ap/"aP; see registers.go
	pendingRegister rune                     // register named by a typed "\"<register>" prefix, waiting for the p/P (or other command) that uses it; 0 means none
	activeRegister  rune                     // pendingRegister as handed to the command being run right now (0 = the unnamed register); see updateNormalMode
	pendingCount    int                      // numeric prefix built up so far for "dd"/"r"/"R" (e.g. "3dd", "2R"); 0 means none typed

	// pendingForceQuit is set by a ctrl+c that got refused because there
	// were unsaved changes (see Update) — a second ctrl+c right after it
	// forces the quit anyway, same as ":q!" after ":q" refuses. Cleared
	// by any other key in between, so it's specifically "the very next
	// key", not "ctrl+c was pressed at some earlier point in the session".
	pendingForceQuit bool

	register []*org.Headline // last deleted (dd/<N>dd/visual d) or yanked (yy) top-level entry/entries, pasted (as copies, in the same order) by p/P; stays pinned in the info buffer at the bottom of the screen (see infoBufferLines) until overwritten by a later delete/yank

	// showRegisters is whether the info buffer lists the registers' contents
	// (see pinnedRegisters) — off by default, toggled by :registers. The
	// "%" register is shown regardless while :review is on, since showing
	// it is what :review is for.
	showRegisters bool

	marks map[rune]*org.Headline // vim-style marks (letter -> headline), set by "m<letter>", jumped to by "'<letter>"; each stays pinned in the info buffer at the bottom of the screen (see infoBufferLines) until cleared

	// immutable holds every headline currently locked by an in-flight
	// :format-links batch (see startFormatLinks/finishFormatLinks) —
	// nothing about it (status, deadline, title/body text, position,
	// deletion) can change until the batch resolves and clears it, since
	// the batch's replacement text is computed against a snapshot of its
	// current content. Shown in the outline via a gutter marker (see
	// lockColumn) and enforced by refuseIfImmutable/filterImmutable.
	immutable map[*org.Headline]bool

	// formatLinksInFlight counts :format-links batches started but not yet
	// finished (see startFormatLinks/finishFormatLinks), for the status
	// line's busy indicator (see busyIndicator).
	formatLinksInFlight int

	// execLog records every external command run since startup (URL
	// formatters, $EDITOR), for :log — see execlog.Log's own doc comment for
	// why it's a pointer rather than a plain value.
	execLog *execlog.Log

	// meetings caches the meetings.Index for the current workspace state —
	// see meetingCache. Nil on a Model constructed as a bare literal.
	meetings *meetingCache

	visualAnchor int // row index where "V" was pressed; the selection spans from here to m.cursor (see visualRange), both ends snapped to whole entries

	// commandSelection is the visual selection ":" was typed from, nil
	// when it was typed in normal mode. Only :run reads it (as the
	// entries it passes as context — see runTargets); every other
	// command ignores it.
	commandSelection []*org.Headline

	// selectModeTargets holds the entries a pending R (selectMode) should
	// apply the chosen status to, if more than just the current one — set
	// when R is invoked from visual mode (the whole selection) or with a
	// numeric prefix (the current entry plus the next N-1, see
	// countRowRange). nil for a plain R, meaning "just the current
	// headline" (see applyChosenStatus).
	selectModeTargets []*org.Headline

	mode               mode
	commandInput       string
	commandCompletions string // space-joined tab-completion matches shown after commandInput, cleared on the next keystroke
	message            string // transient status-line message (e.g. an error), cleared on the next key press

	// commandHistory records every command line actually run via Enter
	// (see runCommand), oldest first, for ↑/↓ recall in updateCommandMode
	// — mirrors vim's own cmdline history, including that it's not
	// deduplicated. commandHistoryPos indexes into it for the entry
	// currently shown; len(commandHistory) means "not navigating" (either
	// a fresh command line, or one being freely typed after some ↑/↓
	// browsing) rather than any real history entry. commandHistoryDraft
	// holds what was typed before the first ↑ started navigating, so ↓
	// can restore it once back past the most recent entry — same as a
	// shell's own history search.
	commandHistory      []string
	commandHistoryPos   int
	commandHistoryDraft string

	selectFilter string // typed so far, in selectMode
	selectIndex  int    // highlighted index within the filtered candidates, in selectMode

	closingNoteInput   string // typed so far, in closingNoteMode
	closingNoteKeyword string // the state chosen in the picker, applied once closingNoteMode resolves
	closingNoteLabel   string // that state's label, for the bulk status message

	// tagTarget is the entry "gt" was invoked on, whose Tags is toggled
	// (added if absent, removed if already present — see applyTagInput)
	// on Enter. tagInput is typed so far; tagCompletions is the
	// space-joined Tab-completion matches against every tag already used
	// somewhere in the workspace (see completeTagInput), shown after
	// tagInput and cleared on the next keystroke, mirroring
	// commandCompletions.
	tagTarget      *org.Headline
	tagInput       string
	tagCompletions string

	searchQuery   string // typed so far, in searchMode
	searchForward bool   // true for "/" (forward), false for "?" (backward)
	searchOrigin  int    // cursor position when the search started, restored on Esc
	// searchOpened holds the folds the in-progress incremental search
	// has opened to reveal its current match — closed again as soon as
	// the query moves on to a match that doesn't need them, or the
	// search is cancelled, and kept open only once Enter confirms it
	// (see performIncrementalSearch).
	searchOpened map[*org.Headline]bool

	lastSearchQuery   string // most recently confirmed search, repeated by n/N
	lastSearchForward bool   // that search's direction ("n" repeats it, "N" reverses it)

	// ins is what insertMode is editing (see insert_mode.go); the zero
	// value outside it.
	ins insertSession

	confirmMessage  string    // prompt shown in confirmMode
	pendingFileEdit *org.File // the file to open in $EDITOR if confirmMode's prompt is accepted ("y")
	pendingRun      string    // the ":run" line (name and args) to save and run if it's accepted, "" if none

	// cfg is every user setting, fully resolved (flags, config file and
	// defaults already merged — see internal/config and cmd/orgtd): which
	// files are the inbox/calendar/meeting-tags files, the agenda window,
	// the editor and URL formatters, :sync-calendar's Google settings, and
	// the icon and color overrides. A Model built without New has the zero
	// Config, i.e. nothing set. Not modified after construction; runtime
	// state that starts from a setting (hideClosedEnabled) is kept apart.
	cfg config.Config
	// kw is cfg's keyword set, as the org parser takes it (see
	// config.Config.OrgKeywords): what every file is parsed with and what
	// says which states are done. Built by New, after the options; the
	// zero value of a Model built without New recognizes no keywords.
	kw org.Keywords
	// cfgSources says which config layer each setting came from (see
	// WithConfigSources), for :config; nil when unknown (tests).
	cfgSources config.Sources

	// bareURLRe is the regexp formatURLs uses to find bare URLs, compiled
	// from cfg.URLFormatterPrefixes at construction time (see
	// extprog.BareURLRegexp).
	bareURLRe *regexp.Regexp

	// clock, if set, replaces time.Now as the source of "now" (see now): for
	// everything time-dependent — the agenda's buckets, CREATED/CLOSED
	// stamps, relative deadline phrases, which meeting is in progress.
	// Nil, the default, means the real clock.
	clock func() time.Time

	reviewActive bool          // the "%" register is on (:review): the inbox's current pending item is pinned in reviewTarget, in every view
	reviewTarget *org.Headline // the inbox item currently pinned for review while reviewActive; nil if the inbox has nothing pending

	// hideClosedEnabled is whether stale DONE/CANCELLED items are currently
	// hidden from the outline (after cfg.HideClosedAfter): off by
	// default (see New), toggled by :toggleclosed, turned on at startup by
	// WithConfig/WithHideClosedAfter.
	hideClosedEnabled bool

	// startView is the view New opens in: cfg.DefaultView, as installed
	// by WithConfig — or, if cfg.DefaultView names a file or folder
	// instead, pathView showing startPath, opened as ":edit startPath"
	// would. Tests that build a Model from individual options leave them
	// at pathView on the org directory.
	startView viewKind
	startPath string

	// syncingCalendar guards against starting a second :sync-calendar
	// while one is in flight — unlike :format-links, a sync never touches
	// any headline the user might be editing, so there's nothing to lock,
	// just this one flag.
	syncingCalendar bool

	// lastCalendarSync is when the calendar was last synced successfully
	// (a wall-clock time — see autoSyncTick, which seeds it from the
	// calendar file's mtime the first time it's zero), and
	// autoSyncRetryAt the earliest an automatic sync may be tried again
	// after one fails (zero: no hold-off). calendarSyncFailed is whether
	// the most recent sync attempt, manual or automatic, failed — shown,
	// with lastCalendarSync, on :calendar's status line.
	lastCalendarSync   time.Time
	autoSyncRetryAt    time.Time
	calendarSyncFailed bool

	readme string // README.md's content, embedded into the binary by the caller (see WithReadme); :help shows it verbatim
}

// now returns the current time: the Model's clock if one was set (see
// WithClock), else the real one. Everything in this package that needs
// "now" asks here rather than calling time.Now, so tests can pin it.
func (m *Model) now() time.Time {
	if m.clock != nil {
		return m.clock()
	}
	return time.Now()
}

// minute is now to the minute, for telling whether rows were built
// before the time last moved on: the agenda's buckets and Meetings
// section, and hide-closed's cutoff, all depend on the time as well as
// the files, and org timestamps go no finer than minutes.
func (m *Model) minute() string {
	return m.now().Format("2006-01-02 15:04")
}

// New builds a viewer model over ws. Every headline starts expanded.
func New(ws *workspace.Workspace, opts ...Option) Model {
	m := Model{
		ws:             ws,
		git:            newGitState(),
		collapsed:      make(map[*org.Headline]bool),
		propsShown:     make(map[*org.Headline]bool),
		dirty:          make(map[*org.File]bool),
		dirtyHeadlines: make(map[*org.Headline]bool),
		history:        newUndoHistory(),
		openedNew:      make(map[*org.File]bool),
		immutable:      make(map[*org.Headline]bool),
		execLog:        &execlog.Log{},
		meetings:       &meetingCache{},
		cfg:            config.Default(),
	}
	for _, opt := range opts {
		opt(&m)
	}
	m.kw = m.cfg.OrgKeywords()
	m.bareURLRe = extprog.BareURLRegexp(m.cfg.URLFormatterPrefixes)
	m.seedLastCalendarSync()
	m.rebuildRows()
	switch {
	case m.startView != pathView:
		// Through the view's own open hook, so :calendar lands on the
		// current meeting as it does when typed. Nothing came before the
		// first view, so there's nowhere for ctrl-o to go back to.
		m.openView(m.startView)
		m.jumpList, m.jumpPos = nil, 0
	case m.startPath != "":
		m.editFile(m.startPath)
		m.jumpList, m.jumpPos = nil, 0
	}
	return m
}

// Init kicks off automatic calendar syncing (see autoSyncTick), if it's
// enabled, with an immediate first check, and polling the main branch
// for other instances' saves (see startPoll).
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if m.autoSyncEnabled() {
		cmds = append(cmds, func() tea.Msg { return autoSyncTickMsg{} })
	}
	if m.git.store != nil {
		cmds = append(cmds, pollTick())
	}
	return tea.Batch(cmds...)
}

// isNamedFile reports whether f is the workspace file whose base name is
// name — one of the configured special files (inbox, calendar,
// meeting-tags), which live directly in the org directory: a file of the
// same name in a subfolder is an ordinary file, not that one.
func (m *Model) isNamedFile(f *org.File, name string) bool {
	return m.ws.IsNamed(f, name)
}

// findCalendarFile returns the workspace file calendarView shows (see
// WithCalendarFile), or nil if it isn't loaded.
func (m *Model) findCalendarFile() *org.File {
	for _, f := range m.ws.Files {
		if m.isNamedFile(f, m.cfg.CalendarFile) {
			return f
		}
	}
	return nil
}

// findMeetingTagsFile returns the workspace file meetingTagsView shows
// (see Config.MeetingTagsFile), or nil if it isn't loaded yet — nothing has
// ever been tagged via "gt" on a calendar entry, so the file doesn't
// exist on disk (see applyMeetingTag, which materializes it lazily on
// first use, mirroring how finishSyncCalendar lazily creates the
// calendar file's own workspace entry).
func (m *Model) findMeetingTagsFile() *org.File {
	for _, f := range m.ws.Files {
		if m.isNamedFile(f, m.cfg.MeetingTagsFile) {
			return f
		}
	}
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if nm, ok := next.(Model); ok {
		nm.dropUntouchedNewFiles()
		nm.keepInsertTargetInView()
		nm.syncWindows()
		next = nm
	}
	return next, cmd
}

// update is Update for the active window; Update then brings every other
// window up to date with whatever it changed (see syncWindows).
func (m Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		widthChanged := m.width != msg.Width
		m.width = msg.Width
		m.height = msg.Height
		if widthChanged && !m.spec().rebuildOnResize {
			// Body lines are wrapped to the width when rows are built
			// (see appendBodyLines), so keep the cursor on its entry.
			h := m.currentHeadline()
			m.rebuildRows()
			if h != nil {
				m.focusHeadline(h)
			}
		}
		if m.spec().rebuildOnResize {
			// Unlike every other view, help view's rows are pre-wrapped
			// to a specific width by glamour (see appendHelpRows) rather
			// than wrapped at render time — so a resize while it's open
			// needs a full rebuild, not just a new pageSize().
			m.rebuildRows()
		}
		return m, nil

	case editFinishedMsg:
		return m.finishEdit(msg)

	case fileEditFinishedMsg:
		return m.finishEditFile(msg)

	case formatLinksMsg:
		return m.finishFormatLinks(msg)

	case syncCalendarMsg:
		return m.finishSyncCalendar(msg)

	case autoSyncTickMsg:
		return m.autoSyncTick()

	case runFinishedMsg:
		return m.finishRun(msg)

	case gitPollMsg:
		return m.startPoll()

	case gitPolledMsg:
		return m.finishPoll(msg)

	case resolveFinishedMsg:
		return m.finishResolve(msg)

	case tea.KeyMsg:
		// In insert mode ctrl-c just leaves it, as in vim (see
		// updateInsertMode), and in a closing note it's Esc, too.
		if msg.String() == "ctrl+c" && !m.inInsertSession() && m.mode != closingNoteMode {
			if len(m.dirty) == 0 || m.pendingForceQuit {
				return m, tea.Quit
			}
			// Mirrors ":q" refusing with unsaved changes (see
			// updateCommandMode) — but ctrl+c has always been an
			// unconditional, no-questions-asked quit, so rather than
			// require switching to ":q!" it accepts a second ctrl+c
			// right after this one as "yes, I meant it".
			m.pendingForceQuit = true
			m.message = "Unsaved changes — :w to save, or ctrl-c again to discard them"
			return m, nil
		}
		m.pendingForceQuit = false

		return modeSpecs[m.mode].update(m, msg)
	}

	return m, nil
}

// updateSearchMode handles "/"/"?" incremental search: every keystroke
// re-searches from searchOrigin (not from wherever the previous partial
// query happened to land), so backspacing genuinely retypes the query
// rather than searching onward from the last match — matching vim's own
// incsearch behavior.
// updateConfirmMode handles a pending yes/no confirmation prompt (see
// confirmMessage). "y"/"Y" accepts; anything else — "n", Esc, or any
// other key — cancels, matching a typical CLI y/N prompt rather than
// requiring a specific "no" keystroke.
func (m Model) updateConfirmMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	accepted := msg.Type == tea.KeyRunes && (string(msg.Runes) == "y" || string(msg.Runes) == "Y")

	pendingFileEdit, pendingRun := m.pendingFileEdit, m.pendingRun
	m.mode = normalMode
	m.confirmMessage = ""
	m.pendingFileEdit = nil
	m.pendingRun = ""

	if !accepted {
		// A declined :run drops the visual selection it was typed from,
		// as a run that went ahead would.
		m.commandSelection = nil
		return m, nil
	}
	if pendingFileEdit != nil {
		return m, m.startEditFile(pendingFileEdit)
	}
	if pendingRun != "" {
		return m, m.launchRun(pendingRun)
	}
	return m, nil
}

// currentRowFile returns the file the cursor's current row belongs to:
// the row's own file if it's a file-header row, else the file that owns
// its headline. Used by startCapture as rollbackInsert's fallback focus
// target when the cursor isn't on a headline (see insertContext.originFile).
func (m *Model) currentRowFile() *org.File {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return nil
	}
	r := m.rows[m.cursor]
	if r.file != nil {
		return r.file
	}
	if r.headline != nil {
		return m.ws.FileOf(r.headline)
	}
	return nil
}

func (m *Model) currentHeadline() *org.Headline {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return nil
	}
	return m.rows[m.cursor].headline
}
