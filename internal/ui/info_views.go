package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/sburnett/orgtd/internal/config"
	"github.com/sburnett/orgtd/internal/execlog"
)

// appendHelpRows appends the rows for :help: README.md's embedded
// content (see WithReadme), rendered through glamour into ANSI-styled
// terminal markdown — headers, emphasis, code blocks, and (the original
// motivation for using glamour at all) properly aligned tables — one
// row per rendered line, same plain-text-row treatment as :log
// otherwise (no further parsing here). Falls back to the raw markdown
// if rendering itself fails (glamour has no reason to fail on our own
// known-good README, but every other external-ish dependency in this
// codebase is handled defensively too). A binary built without a
// readme wired up (WithReadme never called, e.g. a bare Model{} in a
// test) shows a placeholder instead of an empty view.
func (m *Model) appendHelpRows(dst *[]row) {
	if m.readme == "" {
		*dst = append(*dst, row{kind: rowText, text: "No help available."})
		return
	}
	rendered, err := renderMarkdown(m.readme, m.helpWrapWidth())
	if err != nil {
		rendered = m.readme
	}
	for _, line := range strings.Split(strings.TrimRight(rendered, "\n"), "\n") {
		*dst = append(*dst, row{kind: rowText, text: line})
	}
}

// helpWrapWidth is the column width :help's markdown rendering wraps
// to: the terminal's actual width once known (see the WindowSizeMsg
// case in Update, which rebuilds help view's rows on a resize since
// they're wrapped once here rather than at render time), or a
// reasonable default before that first arrives — including in tests,
// which mostly never send one at all.
func (m *Model) helpWrapWidth() int {
	if w := m.listWidth(); w > 0 {
		return w
	}
	return 80
}

// renderMarkdown renders src as terminal-styled markdown via glamour,
// wrapped to width, matching the app's own light/dark and color-profile
// detection (via lipgloss, already resolved and cached from ordinary
// rendering elsewhere) so :help's colors look consistent with
// everything else rather than picking their own independently.
func renderMarkdown(src string, width int) (string, error) {
	style := "light"
	if lipgloss.HasDarkBackground() {
		style = "dark"
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithStandardStyle(style),
		glamour.WithColorProfile(lipgloss.ColorProfile()),
		glamour.WithWordWrap(width),
	)
	if err != nil {
		return "", err
	}
	return r.Render(src)
}

// appendConfigRows appends the rows for config view: one read-only line
// per configurable setting, showing its effective current value (after
// flags/config-file/built-in-default resolution has already happened in
// main.go — this view has no idea which of those a value came from,
// only what it ended up as).
func (m *Model) appendConfigRows(dst *[]row) {
	line := func(format string, args ...any) {
		*dst = append(*dst, row{kind: rowText, text: fmt.Sprintf(format, args...)})
	}
	// from appends which config layer key came from (see
	// WithConfigSources) to the line just added; several keys are
	// listed when one line shows several settings.
	from := func(keys ...string) {
		if m.cfgSources == nil {
			return
		}
		seen := map[string]bool{}
		for _, k := range keys {
			for key, layer := range m.cfgSources {
				if key == k || strings.HasPrefix(key, k+".") {
					seen[layer] = true
				}
			}
		}
		var layers []string
		for _, l := range []string{config.LayerFlag, config.LayerEnv, config.LayerUser, config.LayerRepo, config.LayerDefault} {
			if seen[l] {
				layers = append(layers, l)
			}
		}
		if len(layers) == 0 {
			return
		}
		r := &(*dst)[len(*dst)-1]
		r.text += "  [" + strings.Join(layers, ", ") + "]"
	}

	line("Org directory: %s", m.ws.Dir)
	from("org_dir")

	editor := m.editorCommand()
	if editor == "" {
		editor = "vim (default)"
	}
	line("Editor: %s", editor)
	from("editor")

	if m.cfg.URLFormatter == "" {
		line("URL formatter: (disabled)")
	} else {
		line("URL formatter: %s", m.cfg.URLFormatter)
	}
	from("url_formatter")
	prefixes := "(none)"
	if len(m.cfg.URLFormatterPrefixes) > 0 {
		prefixes = strings.Join(m.cfg.URLFormatterPrefixes, ", ")
	}
	line("URL formatter prefixes: %s", prefixes)
	from("url_formatter_prefixes")

	if formatLinksCmd := m.formatLinksFormatterCmd(); formatLinksCmd == "" {
		line("Format-links URL formatter: (disabled)")
	} else if m.cfg.FormatLinksURLFormatter != "" {
		line("Format-links URL formatter: %s", formatLinksCmd)
	} else {
		line("Format-links URL formatter: %s (same as URL formatter)", formatLinksCmd)
	}
	from("format_links_url_formatter")

	line("Default view: %s", m.cfg.DefaultView)
	from("default_view")
	line("Agenda window: %d days", m.cfg.AgendaWindowDays)
	from("agenda_window_days")
	line("Snippets window: %d days", m.cfg.SnippetsWindowDays)
	from("snippets_window_days")
	line("Inbox file: %s", m.cfg.InboxFile)
	from("inbox_file")
	line("Calendar file: %s", m.cfg.CalendarFile)
	from("calendar_file")
	line("Meeting tags file: %s", m.cfg.MeetingTagsFile)
	from("meeting_tags_file")
	ignored := "(none)"
	if len(m.cfg.OutlineIgnoreFiles) > 0 {
		ignored = strings.Join(m.cfg.OutlineIgnoreFiles, ", ")
	}
	line("Ignored files: %s", ignored)
	from("outline_ignore_files")
	line("Scratch directory: %s", m.scratchDir())
	from("scratch_dir")
	line("Main branch: %s", m.cfg.MainBranch)
	from("main_branch")
	if m.cfg.MergeTool == "" {
		line("Merge tool: %s (same as editor)", editor)
	} else {
		line("Merge tool: %s", m.cfg.MergeTool)
	}
	from("merge_tool")
	line("Hide closed after: %s (currently %s — :toggleclosed to switch)", m.cfg.HideClosedAfter, onOff(m.hideClosedEnabled))
	from("hide_closed_after")
	if len(m.cfg.Commands) == 0 {
		line("Commands (:run): (none configured)")
	} else {
		line("Commands (:run):")
		for _, c := range m.cfg.Commands {
			if c.Context {
				line("  %s: %s (with context)", c.Name, c.Command)
			} else {
				line("  %s: %s", c.Name, c.Command)
			}
		}
	}
	from("commands")
	line("Debug logging: %s", onOff(m.cfg.Debug))
	from("debug")

	if m.cfg.Gcalsync.OAuthClientID == "" || m.cfg.Gcalsync.OAuthClientSecret == "" {
		line("Calendar sync: (not configured — see README's Calendar sync section)")
	} else {
		line("Calendar sync: %s, -%dd/+%dd window", strings.Join(m.cfg.Gcalsync.CalendarIDs, ", "), m.cfg.Gcalsync.SyncPastDays, m.cfg.Gcalsync.SyncFutureDays)
		if m.cfg.Gcalsync.AutoSyncHours > 0 {
			line("Automatic calendar sync: whenever %s is over %d hours old", m.cfg.CalendarFile, m.cfg.Gcalsync.AutoSyncHours)
		} else {
			line("Automatic calendar sync: off")
		}
		if len(m.cfg.Gcalsync.AttendeeTagDomains) > 0 {
			line("Attendee tag domains: %s", strings.Join(m.cfg.Gcalsync.AttendeeTagDomains, ", "))
		} else {
			line("Attendee tag domains: (none — every confirmed attendee is tagged)")
		}
		if len(m.cfg.Gcalsync.AttendeeIgnorePatterns) > 0 {
			line("Attendee ignore patterns: %s", strings.Join(m.cfg.Gcalsync.AttendeeIgnorePatterns, ", "))
		}
	}

	line("Gutter icons: dirty %q (%s), mark (%s), review %q (%s), lock %q (%s), meeting %q (%s); session tags: Claude %q (%s), agy %q (%s)",
		orDefault(m.cfg.Icons.DirtyIcon, defaultDirtyIcon), orDefault(m.cfg.Icons.DirtyColor, defaultDirtyColor),
		orDefault(m.cfg.Icons.MarkColor, defaultMarkColor),
		orDefault(m.cfg.Icons.ReviewIcon, defaultReviewIcon), orDefault(m.cfg.Icons.ReviewColor, defaultReviewColor),
		orDefault(m.cfg.Icons.LockIcon, defaultLockIcon), orDefault(m.cfg.Icons.LockColor, defaultLockColor),
		orDefault(m.cfg.Icons.MeetingIcon, defaultMeetingIcon), orDefault(m.cfg.Icons.MeetingColor, defaultMeetingColor),
		orDefault(m.cfg.Icons.ClaudeIcon, defaultClaudeIcon), orDefault(m.cfg.Icons.ClaudeColor, defaultClaudeColor),
		orDefault(m.cfg.Icons.AgyIcon, defaultAgyIcon), orDefault(m.cfg.Icons.AgyColor, defaultAgyColor))
	from("icons")

	var kws []string
	for _, k := range m.keywords() {
		desc := fmt.Sprintf("%s [%s]", k.Name, k.Shortcut)
		if k.Done {
			desc += " done"
		}
		if k.Agenda != "" {
			desc += " agenda=" + k.Agenda
		}
		if k.Snippets != "" {
			desc += " snippets=" + k.Snippets
		}
		if color := m.keywordColor(k); color != "" {
			desc += " (" + color + ")"
		}
		kws = append(kws, desc)
	}
	line("Keywords: %s", strings.Join(kws, ", "))
	from("keywords")

	line("Colors: file (%s), todo (%s), next (%s), waiting (%s), someday (%s), done (%s), cancelled (%s), tag (%s), done-title (%s), status (%s), timestamp (%s), error (%s), body (%s), caret (%s on %s), highlight (%s), panel (%s), panel-fg (%s), status-bar (%s on %s), inactive status-bar (%s on %s), cursor-row (%s), inactive cursor-row (%s), visual-selection (%s), insert (%s), search-highlight (%s)",
		orDefault(m.cfg.Colors.File, defaultFileColor),
		orDefault(m.cfg.Colors.TODO, defaultTODOColor),
		orDefault(m.cfg.Colors.Next, defaultNextColor),
		orDefault(m.cfg.Colors.Waiting, defaultWaitingColor),
		orDefault(m.cfg.Colors.Someday, defaultSomedayColor),
		orDefault(m.cfg.Colors.Done, defaultDoneColor),
		orDefault(m.cfg.Colors.Cancelled, defaultCancelledColor),
		orDefault(m.cfg.Colors.Tag, defaultTagColor),
		orDefault(m.cfg.Colors.DoneTitle, defaultDoneTitleColor),
		orDefault(m.cfg.Colors.Status, defaultStatusColor),
		orDefault(m.cfg.Colors.Timestamp, defaultTimestampColor),
		orDefault(m.cfg.Colors.Error, defaultErrorColor),
		orDefault(m.cfg.Colors.Body, defaultBodyColor),
		orDefault(m.cfg.Colors.CaretFg, defaultCaretFg), orDefault(m.cfg.Colors.CaretBg, defaultCaretBg),
		orDefault(m.cfg.Colors.HighlightBg, defaultHighlightBg),
		orDefault(m.cfg.Colors.PanelBg, defaultPanelBg),
		orDefault(m.cfg.Colors.PanelFg, defaultPanelFg),
		orDefault(m.cfg.Colors.StatusBarFg, defaultStatusBarFg), orDefault(m.cfg.Colors.StatusBarBg, defaultStatusBarBg),
		orDefault(m.cfg.Colors.StatusBarInactiveFg, defaultStatusBarInactiveFg), orDefault(m.cfg.Colors.StatusBarInactiveBg, defaultStatusBarInactiveBg),
		orDefault(m.cfg.Colors.CursorRowBg, defaultCursorRowBg),
		orDefault(m.cfg.Colors.InactiveCursorRowBg, defaultInactiveCursorRowBg),
		orDefault(m.cfg.Colors.VisualSelectionBg, defaultVisualSelectionBg),
		orDefault(m.cfg.Colors.InsertBg, defaultInsertBg),
		orDefault(m.cfg.Colors.SearchHighlightBg, defaultSearchHighlightBg))
	from("colors")
}

// appendLogRows appends the rows for :log — every external command
// orgtd has run since startup (see execLog), oldest first, each entry
// (a command starting — with its arguments — one line fed to its stdin,
// one of its output lines, or its exit code) stamped with its own
// timestamp, which stream it came from if applicable, and the process's
// pid ("-" if it never actually started), so entries from two commands
// that happened to run concurrently can still be told apart. A snapshot
// taken right now — if a :format-links batch (or anything else) logs
// more while this view is already open, re-run :log to see it; the view
// itself doesn't live-update.
//
// An entry too wide for the window wraps onto continuation rows, indented
// to line up under its text rather than its timestamp, so nothing past
// the right edge (a long consent URL, an error message) is cut off. The
// rows are rebuilt on resize, so they rewrap to the new width.
func (m *Model) appendLogRows(dst *[]row) {
	entries := m.execLog.Snapshot()
	if len(entries) == 0 {
		*dst = append(*dst, row{kind: rowText, text: "No external commands have been run yet."})
		return
	}
	for _, e := range entries {
		prefix := fmt.Sprintf("%s  %-6s  pid %-7s  ", e.Time.Format("15:04:05.000"), e.Kind.Label(), execlog.PIDLabel(e.PID))
		for _, line := range wrapLogEntry(prefix, e.Text, m.listWidth()) {
			*dst = append(*dst, row{kind: rowText, text: line})
		}
	}
}

// minLogTextWidth is the narrowest column wrapLogEntry will squeeze an
// entry's text into beside its prefix; any narrower and it wraps the
// whole line, prefix included, to the full width instead.
const minLogTextWidth = 20

// wrapLogEntry lays out one :log entry — prefix (timestamp, kind, pid)
// then text — in lines no wider than width, breaking text at spaces (and
// hard-breaking a word, such as a URL, that's too long by itself), each
// continuation indented by prefix's width. A non-positive width (not yet
// known) leaves it as one line.
func wrapLogEntry(prefix, text string, width int) []string {
	if width <= 0 || lipgloss.Width(prefix+text) <= width {
		return []string{prefix + text}
	}
	hang := lipgloss.Width(prefix)
	if width-hang < minLogTextWidth {
		return strings.Split(ansi.Wrap(prefix+text, width, ""), "\n")
	}
	lines := strings.Split(ansi.Wrap(text, width-hang, ""), "\n")
	for i := range lines {
		if i == 0 {
			lines[i] = prefix + lines[i]
		} else {
			lines[i] = strings.Repeat(" ", hang) + lines[i]
		}
	}
	return lines
}
