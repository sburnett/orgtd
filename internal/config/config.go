// Package config loads orgtd's optional TOML config file (see README.md's
// "Config file" section for the schema and precedence rules). Every field is optional and defaults to its zero value when
// absent, so the tool works fully with no config file present at all —
// callers treat a zero value as "no override" and fall back to their own
// built-in default.
package config

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/sburnett/orgtd/internal/extprog"
	"github.com/sburnett/orgtd/internal/org"
	"github.com/sburnett/orgtd/internal/workspace"
)

// Config is the config file's contents, and also the shape of orgtd's
// fully resolved settings: cmd/orgtd overlays command-line flags and
// $ORGTD_DIR onto a loaded Config and applies the built-in defaults (see
// ApplyDefaults), and the result is what internal/ui runs on. Most
// top-level fields mirror a command-line flag of the same purpose; an
// explicitly-passed flag always overrides the config value (see
// cmd/orgtd/settings.go).
type Config struct {
	OrgDir string `toml:"org_dir"`
	Editor string `toml:"editor"`

	URLFormatter     string `toml:"url_formatter"`
	AgendaWindowDays int    `toml:"agenda_window_days"`

	// DefaultView is what orgtd opens in: a view named by its ":command"
	// (one of StartViews), or else a file or folder as ":edit" takes it —
	// a path relative to OrgDir, "." for OrgDir itself (see
	// CheckDefaultView). Empty falls back to the built-in default,
	// agenda.
	DefaultView string `toml:"default_view"`

	// SnippetsWindowDays is how many days, today included, the :snippets
	// view looks back over.
	SnippetsWindowDays int `toml:"snippets_window_days"`

	InboxFile string `toml:"inbox_file"`

	// CalendarFile is the base name of the file excluded from the
	// folder views and shown instead, grouped by day, in the :calendar
	// view — the file gcalsync writes. Empty falls back to the built-in
	// default, .calendar.org (a dotfile, so other tools hide it too).
	CalendarFile string `toml:"calendar_file"`

	// MeetingTagsFile is the base name of the file holding durable
	// meeting tags — records mapping one or more Google Calendar
	// recurring/event IDs to a set of tags, so "gt" on a :calendar entry
	// survives :sync-calendar's wholesale regeneration of CalendarFile.
	// Excluded from the folder views and shown instead, as an editable
	// outline of its own, in the :meeting-tags view. Empty falls back to
	// the built-in default, .meeting-tags.org.
	MeetingTagsFile string `toml:"meeting_tags_file"`

	// OutlineIgnoreFiles are filepath.Match globs, matched against a
	// file's base name, for files orgtd never loads: as far as every view
	// is concerned they don't exist (see workspace.Load).
	OutlineIgnoreFiles []string `toml:"outline_ignore_files"`

	// ScratchDir is where editor buffers are written and kept (see
	// internal/ui's scratchFilePath). A leading "~" is expanded, and a
	// relative path is relative to OrgDir. Empty falls back to the
	// built-in default, ".scratch", i.e. a hidden subdirectory of OrgDir.
	ScratchDir string `toml:"scratch_dir"`

	// HideClosedAfter is how long after a DONE/CANCELLED headline's
	// CLOSED timestamp it's hidden from the outline view (the feature can
	// still be toggled off at runtime with :toggleclosed, regardless of
	// this value). Written as a Go duration string ("5m", "1h30m").
	// Zero means "not set", per this package's own zero-value
	// convention, and falls back to the built-in default of 5 minutes.
	HideClosedAfter Duration `toml:"hide_closed_after"`

	// MainBranch is the git branch every save commits to (see
	// internal/gitstore). The org directory's HEAD must be on it for
	// saving to work. Empty falls back to the built-in default, main.
	MainBranch string `toml:"main_branch"`

	// MergeTool is the command :resolve runs on files a save couldn't
	// merge, with their paths appended. Empty means Editor.
	MergeTool string `toml:"merge_tool"`

	// URLFormatterPrefixes are extra bare-URL prefixes recognized beyond
	// the built-in http:// and https://, e.g. "bit.ly/" for a shortlink
	// service or "go/" for an internal go-link convention — text
	// starting with one of these (at a word boundary) gets passed
	// through URLFormatter the same as a real http(s) URL would.
	URLFormatterPrefixes []string `toml:"url_formatter_prefixes"`

	// FormatLinksURLFormatter is the external program :format-links
	// invokes in batch mode (one URL per stdin line, the same number of
	// formatted lines back on stdout) — configured separately from
	// URLFormatter since a batch-capable command may differ from (or
	// take different arguments than) whatever handles a single URL while
	// editing. Empty means "use URLFormatter for :format-links too".
	FormatLinksURLFormatter string `toml:"format_links_url_formatter"`

	// Debug turns on logging (URL formatter attempts/failures, etc.) to
	// a debug.log file next to this config file. Off by default — false
	// is indistinguishable from "not set" (this package's usual
	// zero-value convention), which is fine here since false is also the
	// built-in default.
	Debug bool `toml:"debug"`

	// Gcalsync holds settings for :sync-calendar (see internal/ui and
	// internal/calendarsync), kept under its own section so they read as
	// a distinct, optional block rather than cluttering the top level.
	Gcalsync GcalsyncConfig `toml:"gcalsync"`

	// Icons customizes the outline's gutter markers (see internal/ui's
	// gutter/markColumn/lockColumn/meetingColumn) — kept under its own
	// section, like Gcalsync, since it's an optional block of unrelated
	// settings rather than something that belongs at the top level.
	Icons IconsConfig `toml:"icons"`

	// Colors customizes the rest of orgtd's built-in color scheme (see
	// internal/ui's m.cfg.Colors) — every keyword/tag/timestamp color,
	// the info buffer panel, the status bar, the current-row and
	// visual-selection highlights, and search highlighting. Kept under
	// its own section, like Icons, since it's an optional block of
	// unrelated settings rather than something that belongs at the top
	// level.
	Colors ColorsConfig `toml:"colors"`

	// Keywords is the set of TODO keywords, in the order the status
	// picker lists them — one "[[keywords]]" table per keyword. Empty
	// falls back to DefaultKeywords. When set, it replaces the built-in
	// set entirely rather than adding to it.
	Keywords []KeywordConfig `toml:"keywords"`

	// Commands are the user-defined programs ":run <name>" launches, one
	// "[[commands]]" table each (see CommandConfig). Machine-local: a
	// repo file can't set them, since they name programs to run.
	Commands []CommandConfig `toml:"commands"`
}

// CommandConfig is one "[[commands]]" table: a program ":run <name>"
// runs in the org directory with the terminal handed over, after saving
// every file, reloading whatever it changed on disk once it exits.
type CommandConfig struct {
	// Name is what follows ":run", e.g. "vcs". Non-empty, no whitespace,
	// unique among Commands.
	Name string `toml:"name"`

	// Command is the program and its arguments, split shell-style the
	// same way as editor (see internal/extprog.ParseCommand).
	Command string `toml:"command"`

	// Context passes the entry under the cursor (or the visual
	// selection) to the command, as ORGTD_* environment variables and a
	// JSON file named by $ORGTD_CONTEXT (see internal/ui's
	// buildRunContext).
	Context bool `toml:"context"`
}

// SnippetsSkip is the one snippets role a KeywordConfig can have (its
// Snippets field).
const SnippetsSkip = "skip"

// Agenda roles a KeywordConfig can have (its Agenda field).
const (
	// AgendaNext lists every headline with the keyword under the
	// agenda's "Next Actions" section, dated or not.
	AgendaNext = "next"
	// AgendaSkip keeps headlines with the keyword out of the agenda's
	// dated sections (Overdue/Due Today/Upcoming) entirely.
	AgendaSkip = "skip"
)

// KeywordConfig is one "[[keywords]]" table: a TODO keyword, the
// single-key shortcut that selects it in the status picker, and how it
// looks and behaves.
type KeywordConfig struct {
	// Name is the keyword as written in a headline, e.g. "TODO". It
	// must be non-empty, contain no whitespace, and be unique.
	Name string `toml:"name"`

	// Shortcut is the one character that selects this keyword in the
	// status picker. Empty derives one from Name (its first letter not
	// already taken); see Normalize. "j", "k" and "-" are reserved.
	Shortcut string `toml:"shortcut"`

	// Color is an ANSI code or hex RGB string. Empty falls back to the
	// matching [colors] key for a built-in keyword name (todo_color,
	// ...), then the built-in color, and is otherwise uncolored.
	Color string `toml:"color"`

	// Bold renders the keyword in bold.
	Bold bool `toml:"bold"`

	// Done marks a finished state: entering it stamps CLOSED, and the
	// entry's title is struck through, hidden after
	// hide_closed_after, and skipped by the agenda and :review.
	Done bool `toml:"done"`

	// Agenda is "", AgendaNext or AgendaSkip.
	Agenda string `toml:"agenda"`

	// Snippets is "" or SnippetsSkip, which keeps headlines with the
	// keyword out of the :snippets view.
	Snippets string `toml:"snippets"`
}

// DefaultKeywords returns the built-in keyword set: TODO, NEXT, WAITING,
// SOMEDAY (active) and DONE, CANCELLED (done). Colors are left empty so
// the ui's own defaults and the legacy [colors] keys still apply.
func DefaultKeywords() []KeywordConfig {
	return []KeywordConfig{
		{Name: "TODO", Shortcut: "t", Bold: true},
		{Name: "NEXT", Shortcut: "n", Bold: true, Agenda: AgendaNext},
		{Name: "WAITING", Shortcut: "w", Bold: true},
		{Name: "SOMEDAY", Shortcut: "s", Agenda: AgendaSkip},
		{Name: "DONE", Shortcut: "d", Done: true},
		{Name: "CANCELLED", Shortcut: "c", Done: true, Snippets: SnippetsSkip},
	}
}

// EffectiveKeywords returns c's configured keywords, or the built-in set
// (see DefaultKeywords) if none are configured.
func (c Config) EffectiveKeywords() []KeywordConfig {
	if len(c.Keywords) == 0 {
		return DefaultKeywords()
	}
	return c.Keywords
}

// OrgKeywords returns c's keywords (see EffectiveKeywords) as the set
// the org parser recognizes, split into active and done ones.
func (c Config) OrgKeywords() org.Keywords {
	var active, done []string
	for _, k := range c.EffectiveKeywords() {
		if k.Done {
			done = append(done, k.Name)
		} else {
			active = append(active, k.Name)
		}
	}
	return org.NewKeywords(active, done)
}

// CheckFileNames reports an error if inbox_file, calendar_file or
// meeting_tags_file is set to anything but a plain file name (see
// isBaseName). Each is joined onto org_dir to find the file it names,
// and orgtd writes to all three, :sync-calendar without being asked — so
// a value like "../.zshrc" from a committed .orgtd.toml, which arrives
// via git pull, would otherwise let whoever can push to the repo
// overwrite any file of yours. Unset (empty) values are fine.
func (c *Config) CheckFileNames() error {
	for _, f := range []struct{ key, value string }{
		{"inbox_file", c.InboxFile},
		{"calendar_file", c.CalendarFile},
		{"meeting_tags_file", c.MeetingTagsFile},
	} {
		if f.value != "" && !isBaseName(f.value) {
			return fmt.Errorf("%s: %q must be a plain file name inside the org directory, with no directory part", f.key, f.value)
		}
	}
	return nil
}

// StartViews are the views default_view may name, by their ":command":
// the ones that list entries. :config, :log and :help aren't among them.
// Anything else default_view says is a file or folder (see
// CheckDefaultView).
var StartViews = []string{"agenda", "calendar", "tags", "snippets", "meeting-tags"}

// CheckDefaultView reports an error if c.DefaultView is neither one of
// StartViews nor a path ":edit" could open: relative to the org
// directory, with no ".." climbing out of it, and no backslash (kept
// out everywhere, as for the file-name settings, so a shared .orgtd.toml
// stays portable). Whether the path exists is up to the UI, which opens
// a missing file as a new, empty one, as ":edit" does.
func (c *Config) CheckDefaultView() error {
	v := c.DefaultView
	if v == "" || slices.Contains(StartViews, v) {
		return nil
	}
	if slices.Contains(otherViews, v) {
		return fmt.Errorf("default_view: orgtd can't open in %q; use one of %s, or a file or folder", v, strings.Join(StartViews, ", "))
	}
	clean := path.Clean(v)
	if strings.Contains(v, `\`) || path.IsAbs(v) || clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("default_view: %q is neither a view (%s) nor a file or folder inside the org directory", v, strings.Join(StartViews, ", "))
	}
	return nil
}

// otherViews are views default_view can't name (see StartViews), so a
// value naming one is an error rather than taken for a path.
var otherViews = []string{"config", "log", "help"}

// CheckDefaultViewPath reports an error if c.DefaultView names a path
// (anything but one of StartViews) with nothing at it in the org
// directory orgDir: no such folder, and no such file, with or without
// ".org" added — most likely a typo, which would otherwise open as a
// new, empty file.
func (c *Config) CheckDefaultViewPath(orgDir string) error {
	v := c.DefaultView
	if v == "" || slices.Contains(StartViews, v) {
		return nil
	}
	p := filepath.Join(orgDir, filepath.FromSlash(v))
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	if _, err := os.Stat(p + ".org"); err == nil && path.Ext(v) != ".org" {
		return nil
	}
	hint := ""
	if v == "outline" {
		hint = ` (the outline view is now ":e .", so default_view = ".")`
	}
	return fmt.Errorf("default_view: %q is neither a view (%s) nor a file or folder in %s%s", v, strings.Join(StartViews, ", "), orgDir, hint)
}

// isBaseName reports whether name is a plain file name: no path
// separator of either kind (a backslash is one on Windows, so it's
// rejected everywhere, keeping a shared .orgtd.toml portable), and not
// "." or "..".
func isBaseName(name string) bool {
	return !strings.ContainsAny(name, `/\`) && name != "." && name != ".."
}

// Normalize checks the file-name settings (see CheckFileNames), validates
// c.Keywords and fills in any missing shortcuts, returning the first
// problem found. An empty keyword list is left alone.
func (c *Config) Normalize() error {
	if err := c.CheckFileNames(); err != nil {
		return err
	}
	if err := c.CheckDefaultView(); err != nil {
		return err
	}
	if err := c.checkCommands(); err != nil {
		return err
	}
	if len(c.Keywords) == 0 {
		return nil
	}
	names := make(map[string]bool)
	shortcuts := make(map[string]bool)
	for i := range c.Keywords {
		k := &c.Keywords[i]
		if k.Name == "" || strings.ContainsAny(k.Name, " \t:") {
			return fmt.Errorf("keywords[%d]: name %q must be non-empty with no whitespace or ':'", i, k.Name)
		}
		if names[k.Name] {
			return fmt.Errorf("keywords[%d]: duplicate name %q", i, k.Name)
		}
		names[k.Name] = true
		switch k.Agenda {
		case "", AgendaNext, AgendaSkip:
		default:
			return fmt.Errorf("keyword %s: agenda must be %q or %q, got %q", k.Name, AgendaNext, AgendaSkip, k.Agenda)
		}
		if k.Snippets != "" && k.Snippets != SnippetsSkip {
			return fmt.Errorf("keyword %s: snippets must be %q, got %q", k.Name, SnippetsSkip, k.Snippets)
		}
		if k.Shortcut == "" {
			continue
		}
		if len([]rune(k.Shortcut)) != 1 || strings.ContainsAny(k.Shortcut, "jk-") {
			return fmt.Errorf("keyword %s: shortcut %q must be a single character other than j, k or -", k.Name, k.Shortcut)
		}
		k.Shortcut = strings.ToLower(k.Shortcut)
		if shortcuts[k.Shortcut] {
			return fmt.Errorf("keyword %s: duplicate shortcut %q", k.Name, k.Shortcut)
		}
		shortcuts[k.Shortcut] = true
	}
	for i := range c.Keywords {
		k := &c.Keywords[i]
		if k.Shortcut != "" {
			continue
		}
		for _, r := range strings.ToLower(k.Name) {
			s := string(r)
			if !shortcuts[s] && !strings.ContainsAny(s, "jk-") {
				k.Shortcut = s
				shortcuts[s] = true
				break
			}
		}
		if k.Shortcut == "" {
			return fmt.Errorf("keyword %s: no free shortcut; set one explicitly", k.Name)
		}
	}
	return nil
}

// checkCommands validates c.Commands: each needs a name with no
// whitespace, unique among them, and a non-empty command.
func (c *Config) checkCommands() error {
	names := make(map[string]bool)
	for i, cmd := range c.Commands {
		if cmd.Name == "" || strings.ContainsAny(cmd.Name, " \t") {
			return fmt.Errorf("commands[%d]: name %q must be non-empty with no whitespace", i, cmd.Name)
		}
		if names[cmd.Name] {
			return fmt.Errorf("commands[%d]: duplicate name %q", i, cmd.Name)
		}
		names[cmd.Name] = true
		if strings.TrimSpace(cmd.Command) == "" {
			return fmt.Errorf("command %s: command must not be empty", cmd.Name)
		}
	}
	return nil
}

// removedKeys are settings orgtd no longer reads, each with how to
// replace it. Load refuses a user config file still setting one, rather
// than silently ignoring it the way TOML decoding would.
var removedKeys = map[string]string{
	"vcs_editor":              "replace it with a [[commands]] table, e.g. name = \"vcs\", command = \"gitui\", and use :run vcs",
	"hide_closed_after_hours": "replace it with hide_closed_after, a duration such as \"5m\" or \"24h\"",
}

// Duration is a time.Duration read from the config file as a Go duration
// string ("5m", "1h30m"), as time.ParseDuration takes it.
type Duration time.Duration

// UnmarshalText parses a duration string; the TOML decoder calls it.
func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return err
	}
	*d = Duration(v)
	return nil
}

// MarshalText writes d as String does.
func (d Duration) MarshalText() ([]byte, error) {
	return []byte(d.String()), nil
}

// String is d as a duration string without zero trailing units: "5m"
// rather than time.Duration's "5m0s", "24h" rather than "24h0m0s".
func (d Duration) String() string {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// checkRemovedKeys reports the first key in raw that's in removedKeys.
func checkRemovedKeys(raw map[string]any) error {
	for key, fix := range removedKeys {
		if _, ok := raw[key]; ok {
			return fmt.Errorf("%s is no longer supported: %s", key, fix)
		}
	}
	return nil
}

// Built-in keyword colors (wildcharm dark; see README's "Config file").
const (
	DefaultTODOColor      = "#d7005f" // Error/Removed red
	DefaultNextColor      = "#ffaf00" // Type/WarningMsg/WildMenu orange
	DefaultWaitingColor   = "#875fff" // Special purple
	DefaultSomedayColor   = "#767676" // Comment grey
	DefaultDoneColor      = "#00d75f" // Constant/Added green
	DefaultCancelledColor = "#585858" // LineNr/Conceal dark grey

	DefaultTagColor       = "#00d7d7" // PreProc cyan
	DefaultTimestampColor = "#ff87ff" // Identifier/Question magenta
)

// KeywordColor resolves k's color: its own color, else (for a built-in
// keyword name) the matching [colors] key, else that keyword's built-in
// color; "" (uncolored) for any other keyword.
func (c Config) KeywordColor(k KeywordConfig) string {
	if k.Color != "" {
		return k.Color
	}
	pick := func(set, def string) string {
		if set != "" {
			return set
		}
		return def
	}
	switch k.Name {
	case "TODO":
		return pick(c.Colors.TODO, DefaultTODOColor)
	case "NEXT":
		return pick(c.Colors.Next, DefaultNextColor)
	case "WAITING":
		return pick(c.Colors.Waiting, DefaultWaitingColor)
	case "SOMEDAY":
		return pick(c.Colors.Someday, DefaultSomedayColor)
	case "DONE":
		return pick(c.Colors.Done, DefaultDoneColor)
	case "CANCELLED":
		return pick(c.Colors.Cancelled, DefaultCancelledColor)
	}
	return ""
}

// IconsConfig is the "[icons]" section of the config file: the
// character and color of each marker the outline draws in its gutter
// column, to the left of every entry. Every field is optional and falls
// back to orgtd's own built-in glyph/color when unset, same as the rest
// of Config. There's no command-line flag for any of these — like
// Gcalsync, this is config-file only.
type IconsConfig struct {
	// DirtyIcon/DirtyColor style the marker shown on any entry with
	// unsaved changes (default: "+", a warm red).
	DirtyIcon  string `toml:"dirty_icon"`
	DirtyColor string `toml:"dirty_color"`

	// MarkColor styles a vim-style mark's letter ("m<letter>"), both in
	// the gutter and pinned in the info buffer at the bottom of the
	// screen (default: a pink). There's no MarkIcon since the glyph is
	// always the mark's own letter, chosen by whoever set the mark, not
	// a fixed character.
	MarkColor string `toml:"mark_color"`

	// ReviewIcon/ReviewColor style the marker on :review's pinned
	// inbox item, both in the gutter and pinned in the info buffer at
	// the bottom of the screen (default: "●", the same pink as
	// MarkColor).
	ReviewIcon  string `toml:"review_icon"`
	ReviewColor string `toml:"review_color"`

	// LockIcon/LockColor style the marker on an entry currently locked
	// by an in-flight :format-links batch (default: "◆", an orange).
	LockIcon  string `toml:"lock_icon"`
	LockColor string `toml:"lock_color"`

	// MeetingIcon/MeetingColor style the marker on an entry attached to
	// a calendar meeting via "gM" (default: "▣", a blue).
	MeetingIcon  string `toml:"meeting_icon"`
	MeetingColor string `toml:"meeting_color"`

	// ClaudeIcon/ClaudeColor style the tag generated on an entry with a
	// CLAUDE_SESSION property (see scripts/claude_entry.py) — shown with
	// the entry's tags rather than in the gutter (default: "✻", Claude's
	// orange).
	ClaudeIcon  string `toml:"claude_icon"`
	ClaudeColor string `toml:"claude_color"`

	// AgyIcon/AgyColor style the tag generated on an entry with an
	// AGY_SESSION property (see scripts/agy_entry.py), the same way
	// (default: "▲", a blue).
	AgyIcon  string `toml:"agy_icon"`
	AgyColor string `toml:"agy_color"`
}

// ColorsConfig is the "[colors]" section of the config file: the rest of
// orgtd's color scheme, beyond the gutter markers IconsConfig already
// covers. Every field is optional and falls back to orgtd's own built-in
// color (which matches the dark variant of vim's "wildcharm" colorscheme
// — see README.md) when unset, same as the rest of Config. There's no
// command-line flag for any of these — like Gcalsync and Icons, this is
// config-file only. A color is either an ANSI color code ("0"-"255") or
// a hex RGB string ("#ff8700"), per lipgloss's own Color type.
type ColorsConfig struct {
	// File colors a file's own header row (default: a blue).
	File string `toml:"file_color"`

	// TODO/Next/Waiting/Someday/Done/Cancelled color a headline's TODO
	// keyword (defaults: red, orange, purple, grey, green, dark grey).
	TODO      string `toml:"todo_color"`
	Next      string `toml:"next_color"`
	Waiting   string `toml:"waiting_color"`
	Someday   string `toml:"someday_color"`
	Done      string `toml:"done_color"`
	Cancelled string `toml:"cancelled_color"`

	// Tag colors an entry's ":tag:" text (default: a cyan).
	Tag string `toml:"tag_color"`

	// DoneTitle colors (and strikes through) a DONE/CANCELLED entry's
	// title (default: a grey).
	DoneTitle string `toml:"done_title_color"`

	// Status colors muted status/info text: the directory path on the
	// status line, register/overflow summaries, and the visual-mode
	// banner (default: a grey).
	Status string `toml:"status_color"`

	// Timestamp colors a SCHEDULED/DEADLINE/CREATED/CLOSED date (default:
	// a magenta).
	Timestamp string `toml:"timestamp_color"`

	// Error colors an error message on the command line (default: the
	// same red as TODO).
	Error string `toml:"error_color"`

	// Body colors an entry's free-text body lines (default: the same
	// grey as Status).
	Body string `toml:"body_color"`

	// CaretFg/CaretBg color the command-line's text-cursor caret — a
	// solid block, like a terminal cursor (defaults: black on white).
	CaretFg string `toml:"caret_fg"`
	CaretBg string `toml:"caret_bg"`

	// HighlightBg tints the background of the currently highlighted
	// candidate in an overlay list — the "R"/status picker and "gM"
	// meeting picker (default: a grey).
	HighlightBg string `toml:"highlight_bg"`

	// PanelBg tints the info buffer (review/marks/register, links,
	// meeting detail, tag/command-completion matches, the status and
	// "gM" meeting pickers) (default: a dark grey).
	PanelBg string `toml:"panel_bg"`

	// PanelFg colors the plain item text in the info buffer's Links/
	// Meeting sections and completion lists (default: a light grey).
	PanelFg string `toml:"panel_fg"`

	// StatusBarBg/StatusBarFg color the one-line status bar at the bottom
	// of the screen (defaults: black on a light grey).
	StatusBarBg string `toml:"status_bar_bg"`
	StatusBarFg string `toml:"status_bar_fg"`

	// StatusBarInactiveBg/StatusBarInactiveFg color the status bar of
	// every window but the active one, once the screen is split (defaults:
	// black on a slightly darker grey than StatusBarBg's).
	StatusBarInactiveBg string `toml:"status_bar_inactive_bg"`
	StatusBarInactiveFg string `toml:"status_bar_inactive_fg"`

	// CursorRowBg highlights the row under the cursor, filling the whole
	// terminal width (default: a blue).
	CursorRowBg string `toml:"cursor_row_bg"`

	// InactiveCursorRowBg highlights the row under the cursor in every
	// window but the active one, once the screen is split (default: a
	// faint blue, so the bright CursorRowBg marks the active window).
	InactiveCursorRowBg string `toml:"inactive_cursor_row_bg"`

	// VisualSelectionBg highlights the part of a visual-mode selection
	// that isn't the cursor's own entry (default: a darker tint of
	// CursorRowBg's blue).
	VisualSelectionBg string `toml:"visual_selection_bg"`

	// InsertBg is the background of the entry being edited in insert
	// mode, in place of CursorRowBg (default: a dark green).
	InsertBg string `toml:"insert_bg"`

	// SearchHighlightBg marks every occurrence of the active search term
	// (vim's 'hlsearch') (default: a dark green).
	SearchHighlightBg string `toml:"search_highlight_bg"`
}

// GcalsyncConfig is the "[gcalsync]" section of the config file: settings
// for :sync-calendar, which regenerates CalendarFile (see
// Config.CalendarFile) from Google Calendar.
type GcalsyncConfig struct {
	// OAuthClientID and OAuthClientSecret are the installed-app OAuth2
	// client credentials :sync-calendar uses to authenticate to the
	// Google Calendar API. Every user is expected to create their own
	// OAuth client (Google Cloud Console, "Desktop app" type) rather
	// than share one baked into the binary, since a distributed client
	// secret can't actually stay secret.
	OAuthClientID     string `toml:"oauth_client_id"`
	OAuthClientSecret string `toml:"oauth_client_secret"`

	// CalendarIDs are the Google Calendar IDs to sync, e.g. "primary" or
	// an email address for a secondary/shared calendar.
	CalendarIDs []string `toml:"calendar_ids"`

	// SyncPastDays and SyncFutureDays bound the sync window around now
	// (e.g. 1/14 means from yesterday through two weeks from now).
	SyncPastDays   int `toml:"sync_past_days"`
	SyncFutureDays int `toml:"sync_future_days"`

	// AttendeeTagDomains restricts the "@username" tags synced events
	// get for their confirmed attendees (see internal/calendarsync's
	// BuildFile) to attendees whose email address ends in one of these
	// domains, e.g. ["example.com"] to tag only coworkers and drop
	// external guests, vendors, room/resource calendars, etc. Empty (the
	// default) means no restriction — every confirmed attendee is
	// tagged, regardless of domain, same as before this setting existed.
	// Matched case-insensitively; a leading "@" on a configured domain is
	// ignored, so "example.com" and "@example.com" behave the same.
	AttendeeTagDomains []string `toml:"attendee_tag_domains"`

	// AttendeeIgnorePatterns excludes any attendee whose email matches
	// one of these glob patterns from consideration entirely — checked
	// before AttendeeTagDomains, and unrelated to it. Each pattern is
	// matched case-insensitively against the whole address using
	// filepath.Match syntax ("*" matches any run of characters, "?" a
	// single one), e.g. ["c_*@*"] to drop the synthetic "c_...@..."
	// attendees Google Calendar attaches to represent a resource/room
	// booking. Empty (the default) means no exclusions.
	AttendeeIgnorePatterns []string `toml:"attendee_ignore_patterns"`

	// AutoSyncHours is how stale CalendarFile may get, while orgtd is
	// running, before it syncs again on its own (see internal/ui's
	// autoSyncTick) — at startup too, if the file on disk is already
	// that old. Unattended syncs never open a browser: until a manual
	// :sync-calendar has signed in once, they're skipped. Zero means the
	// default (24); negative turns automatic syncing off entirely.
	AutoSyncHours int `toml:"auto_sync_hours"`
}

// Default returns a Config with every setting that has a built-in default
// set to it, and everything else zero. It is the single source of those
// defaults: ui.New starts from it, and ApplyDefaults fills from it.
func Default() Config {
	return Config{
		AgendaWindowDays:   14,
		DefaultView:        "agenda",
		SnippetsWindowDays: 7,
		InboxFile:          "inbox.org",
		CalendarFile:       ".calendar.org",
		MeetingTagsFile:    ".meeting-tags.org",
		ScratchDir:         ".scratch",
		HideClosedAfter:    Duration(5 * time.Minute),
		MainBranch:         "main",
		Keywords:           DefaultKeywords(),
		Gcalsync: GcalsyncConfig{
			CalendarIDs:    []string{"primary"},
			SyncPastDays:   1,
			SyncFutureDays: 14,
			AutoSyncHours:  24,
		},
	}
}

// ApplyDefaults replaces every unset setting that has a built-in default
// (see Default) with it, in place: a zero string, a non-positive agenda
// window or hide-closed delay, an empty calendar-ID list, or a zero sync
// window or auto-sync interval. Zero is how this package says "not set" (see Load), so a
// settings value that's gone through flag/config merging only needs this
// once at the end to be fully resolved.
func (c *Config) ApplyDefaults() {
	d := Default()
	if c.AgendaWindowDays <= 0 {
		c.AgendaWindowDays = d.AgendaWindowDays
	}
	if c.DefaultView == "" {
		c.DefaultView = d.DefaultView
	}
	if c.SnippetsWindowDays <= 0 {
		c.SnippetsWindowDays = d.SnippetsWindowDays
	}
	if c.InboxFile == "" {
		c.InboxFile = d.InboxFile
	}
	if c.CalendarFile == "" {
		c.CalendarFile = d.CalendarFile
	}
	if c.MeetingTagsFile == "" {
		c.MeetingTagsFile = d.MeetingTagsFile
	}
	if c.ScratchDir == "" {
		c.ScratchDir = d.ScratchDir
	}
	if c.HideClosedAfter <= 0 {
		c.HideClosedAfter = d.HideClosedAfter
	}
	if c.MainBranch == "" {
		c.MainBranch = d.MainBranch
	}
	if len(c.Keywords) == 0 {
		c.Keywords = d.Keywords
	}
	if len(c.Gcalsync.CalendarIDs) == 0 {
		c.Gcalsync.CalendarIDs = d.Gcalsync.CalendarIDs
	}
	if c.Gcalsync.SyncPastDays == 0 {
		c.Gcalsync.SyncPastDays = d.Gcalsync.SyncPastDays
	}
	if c.Gcalsync.SyncFutureDays == 0 {
		c.Gcalsync.SyncFutureDays = d.Gcalsync.SyncFutureDays
	}
	if c.Gcalsync.AutoSyncHours == 0 {
		c.Gcalsync.AutoSyncHours = d.Gcalsync.AutoSyncHours
	}
}

// DefaultPath returns the config file location orgtd reads unless
// overridden: $XDG_CONFIG_HOME/orgtd/config.toml, or
// ~/.config/orgtd/config.toml if $XDG_CONFIG_HOME is unset, per the XDG
// Base Directory spec's own fallback.
func DefaultPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "orgtd", "config.toml")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".config", "orgtd", "config.toml")
	}
	return filepath.Join(home, ".config", "orgtd", "config.toml")
}

// Load reads and parses the TOML config file at path. A missing file is
// not an error — it returns a zero-value Config, so every field falls
// back to its caller's default — since the config file is entirely
// optional; any other read or parse failure is returned so a malformed
// or unreadable file the user actually created isn't silently ignored.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Config{}, nil
		}
		return nil, fmt.Errorf("config: reading %s: %w", path, err)
	}
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("config: parsing %s: %w", path, err)
	}
	if err := checkRemovedKeys(raw); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	var c Config
	if err := toml.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("config: parsing %s: %w", path, err)
	}
	c.OrgDir = expandHome(c.OrgDir)
	if err := c.Normalize(); err != nil {
		return nil, fmt.Errorf("config: %s: %w", path, err)
	}
	return &c, nil
}

// expandHome expands a leading "~" or "~/..." in path to the user's home
// directory, the way a shell would — TOML string values get no such
// treatment on their own, but the documented config example
// (org_dir = "~/org") relies on it.
func expandHome(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	if path == "~" {
		return home
	}
	return filepath.Join(home, path[2:])
}

// ScratchPath resolves ScratchDir for the org directory orgDir: a
// leading "~" is expanded, and a relative path is taken from orgDir.
func (c *Config) ScratchPath(orgDir string) string {
	dir := extprog.ExpandHome(c.ScratchDir)
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(orgDir, dir)
}

// WorkspaceFilter returns which files under the org directory orgDir are
// loaded and saved (see workspace.Filter): every *.org file but those
// OutlineIgnoreFiles matches, those in dot-directories, and those in the
// scratch directory.
func (c *Config) WorkspaceFilter(orgDir string) workspace.Filter {
	return workspace.NewFilter(orgDir, c.OutlineIgnoreFiles, c.ScratchPath(orgDir))
}
