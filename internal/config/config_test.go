package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sburnett/orgtd/internal/org"
)

func TestLoadMissingFileReturnsZeroValueNoError(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "does-not-exist.toml"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(*c, Config{}) {
		t.Errorf("Load(missing) = %+v, want zero value", *c)
	}
}

func TestLoadParsesAllFields(t *testing.T) {
	path := writeConfig(t, `
org_dir = "/tmp/myorg"
editor = "emacsclient -t"
url_formatter = "url2org"
agenda_window_days = 30
default_view = "outline"
inbox_file = "capture.org"
calendar_file = "my-calendar.org"
outline_ignore_files = ["archive*.org", "old.org"]
url_formatter_prefixes = ["bit.ly/", "go/"]
format_links_url_formatter = "batch-formatter"
hide_closed_after = "48h"
debug = true

[gcalsync]
oauth_client_id = "client-id"
oauth_client_secret = "client-secret"
calendar_ids = ["primary", "team@example.com"]
sync_past_days = 2
sync_future_days = 21
attendee_tag_domains = ["example.com", "example.org"]
attendee_ignore_patterns = ["c_*@*", "*@resource.calendar.google.com"]
auto_sync_hours = 6

[icons]
dirty_icon = "*"
dirty_color = "1"
mark_color = "2"
review_icon = "@"
review_color = "3"
lock_icon = "#"
lock_color = "4"
meeting_icon = "%"
meeting_color = "5"

[colors]
file_color = "#111111"
todo_color = "#222222"
next_color = "#333333"
waiting_color = "#444444"
someday_color = "#555555"
done_color = "#666666"
cancelled_color = "#777777"
tag_color = "#888888"
done_title_color = "#999999"
status_color = "#aaaaaa"
timestamp_color = "#bbbbbb"
error_color = "#cccccc"
body_color = "#dddddd"
caret_fg = "#eeeeee"
caret_bg = "#ffffff"
highlight_bg = "#101010"
panel_bg = "#202020"
status_bar_bg = "#303030"
status_bar_fg = "#404040"
cursor_row_bg = "#505050"
visual_selection_bg = "#606060"
search_highlight_bg = "#707070"
`)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := Config{
		OrgDir:                  "/tmp/myorg",
		Editor:                  "emacsclient -t",
		URLFormatter:            "url2org",
		AgendaWindowDays:        30,
		DefaultView:             "outline",
		InboxFile:               "capture.org",
		CalendarFile:            "my-calendar.org",
		OutlineIgnoreFiles:      []string{"archive*.org", "old.org"},
		URLFormatterPrefixes:    []string{"bit.ly/", "go/"},
		FormatLinksURLFormatter: "batch-formatter",
		HideClosedAfter:         Duration(48 * time.Hour),
		Debug:                   true,
		Gcalsync: GcalsyncConfig{
			OAuthClientID:          "client-id",
			OAuthClientSecret:      "client-secret",
			CalendarIDs:            []string{"primary", "team@example.com"},
			SyncPastDays:           2,
			SyncFutureDays:         21,
			AttendeeTagDomains:     []string{"example.com", "example.org"},
			AttendeeIgnorePatterns: []string{"c_*@*", "*@resource.calendar.google.com"},
			AutoSyncHours:          6,
		},
		Icons: IconsConfig{
			DirtyIcon:    "*",
			DirtyColor:   "1",
			MarkColor:    "2",
			ReviewIcon:   "@",
			ReviewColor:  "3",
			LockIcon:     "#",
			LockColor:    "4",
			MeetingIcon:  "%",
			MeetingColor: "5",
		},
		Colors: ColorsConfig{
			File:              "#111111",
			TODO:              "#222222",
			Next:              "#333333",
			Waiting:           "#444444",
			Someday:           "#555555",
			Done:              "#666666",
			Cancelled:         "#777777",
			Tag:               "#888888",
			DoneTitle:         "#999999",
			Status:            "#aaaaaa",
			Timestamp:         "#bbbbbb",
			Error:             "#cccccc",
			Body:              "#dddddd",
			CaretFg:           "#eeeeee",
			CaretBg:           "#ffffff",
			HighlightBg:       "#101010",
			PanelBg:           "#202020",
			StatusBarBg:       "#303030",
			StatusBarFg:       "#404040",
			CursorRowBg:       "#505050",
			VisualSelectionBg: "#606060",
			SearchHighlightBg: "#707070",
		},
	}
	if !reflect.DeepEqual(*c, want) {
		t.Errorf("Load = %+v, want %+v", *c, want)
	}
}

func TestLoadExpandsHomeInOrgDir(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory available")
	}

	cases := []struct{ raw, want string }{
		{"~", home},
		{"~/org", filepath.Join(home, "org")},
		{"~/deeply/nested", filepath.Join(home, "deeply/nested")},
		{"/absolute/path", "/absolute/path"}, // unaffected
		{"", ""},                             // unaffected (unset)
	}
	for _, c := range cases {
		path := writeConfig(t, "org_dir = \""+c.raw+"\"\n")
		got, err := Load(path)
		if err != nil {
			t.Fatalf("Load(%q): %v", c.raw, err)
		}
		if got.OrgDir != c.want {
			t.Errorf("Load(org_dir=%q).OrgDir = %q, want %q", c.raw, got.OrgDir, c.want)
		}
	}
}

func TestLoadRejectsMalformedTOML(t *testing.T) {
	path := writeConfig(t, "this is not valid toml [[[")
	if _, err := Load(path); err == nil {
		t.Error("Load(malformed) = nil error, want a parse error")
	}
}

func TestLoadPropagatesUnreadableFile(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root: file permissions don't block reads")
	}
	path := writeConfig(t, "org_dir = \"/tmp/x\"\n")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
	if _, err := Load(path); err == nil {
		t.Error("Load(unreadable) = nil error, want a read error")
	}
}

func TestDefaultPathUsesXDGConfigHomeWhenSet(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg-home")
	if got, want := DefaultPath(), filepath.Join("/xdg-home", "orgtd", "config.toml"); got != want {
		t.Errorf("DefaultPath() = %q, want %q", got, want)
	}
}

func TestDefaultPathFallsBackToDotConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory available")
	}
	if got, want := DefaultPath(), filepath.Join(home, ".config", "orgtd", "config.toml"); got != want {
		t.Errorf("DefaultPath() = %q, want %q", got, want)
	}
}

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestApplyDefaultsFillsOnlyUnsetSettings(t *testing.T) {
	c := Config{
		AgendaWindowDays: 3,
		InboxFile:        "mine.org",
		Gcalsync:         GcalsyncConfig{CalendarIDs: []string{"work"}, SyncFutureDays: 30},
	}
	c.ApplyDefaults()
	d := Default()

	if c.AgendaWindowDays != 3 || c.InboxFile != "mine.org" || c.Gcalsync.SyncFutureDays != 30 || c.Gcalsync.CalendarIDs[0] != "work" {
		t.Errorf("ApplyDefaults overwrote explicitly set values: %+v", c)
	}
	if c.CalendarFile != d.CalendarFile || c.MeetingTagsFile != d.MeetingTagsFile || c.ScratchDir != d.ScratchDir ||
		c.HideClosedAfter != d.HideClosedAfter || c.Gcalsync.SyncPastDays != d.Gcalsync.SyncPastDays {
		t.Errorf("ApplyDefaults left unset values unset: %+v", c)
	}
}

func TestApplyDefaultsTreatsNonPositiveWindowsAsUnset(t *testing.T) {
	c := Config{AgendaWindowDays: -2, HideClosedAfter: Duration(-time.Minute)}
	c.ApplyDefaults()
	if c.AgendaWindowDays != 14 || c.HideClosedAfter != Duration(5*time.Minute) {
		t.Errorf("non-positive settings = %d/%v, want the defaults 14/5m", c.AgendaWindowDays, c.HideClosedAfter)
	}
}

func TestDefaultIsFullyResolved(t *testing.T) {
	d := Default()
	before := d
	d.ApplyDefaults()
	if d.AgendaWindowDays != before.AgendaWindowDays || d.InboxFile != before.InboxFile || len(d.Gcalsync.CalendarIDs) != 1 {
		t.Errorf("ApplyDefaults changed Default(): %+v -> %+v", before, d)
	}
}

func TestLoadParsesKeywordsAndDerivesShortcuts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `
[[keywords]]
name = "TODO"
shortcut = "T"
color = "#112233"
bold = true

[[keywords]]
name = "TRIAGE"

[[keywords]]
name = "DROPPED"
done = true
agenda = "skip"
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, k := range c.Keywords {
		got = append(got, k.Name+":"+k.Shortcut)
	}
	if want := []string{"TODO:t", "TRIAGE:r", "DROPPED:d"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keywords = %v, want %v", got, want)
	}
	if !c.Keywords[2].Done || c.Keywords[2].Agenda != AgendaSkip || c.Keywords[0].Color != "#112233" {
		t.Errorf("fields not parsed: %+v", c.Keywords)
	}
}

func TestLoadRejectsBadKeywords(t *testing.T) {
	for name, body := range map[string]string{
		"duplicate name":     "[[keywords]]\nname='A'\n[[keywords]]\nname='A'\n",
		"duplicate shortcut": "[[keywords]]\nname='A'\nshortcut='x'\n[[keywords]]\nname='B'\nshortcut='x'\n",
		"reserved shortcut":  "[[keywords]]\nname='A'\nshortcut='j'\n",
		"long shortcut":      "[[keywords]]\nname='A'\nshortcut='ab'\n",
		"space in name":      "[[keywords]]\nname='A B'\n",
		"empty name":         "[[keywords]]\nshortcut='a'\n",
		"bad agenda":         "[[keywords]]\nname='A'\nagenda='x'\n",
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("%s: Load succeeded, want error", name)
		}
	}
}

func TestApplyDefaultsFillsKeywords(t *testing.T) {
	var c Config
	c.ApplyDefaults()
	if len(c.Keywords) != 6 || c.Keywords[0].Name != "TODO" {
		t.Errorf("Keywords = %+v, want the six built-ins", c.Keywords)
	}
}

func TestLoadParsesCommands(t *testing.T) {
	path := writeConfig(t, `
[[commands]]
name = "vcs"
command = "gitui"
[[commands]]
name = "sync"
command = "~/bin/sync --quiet"
context = true
`)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []CommandConfig{{Name: "vcs", Command: "gitui"}, {Name: "sync", Command: "~/bin/sync --quiet", Context: true}}
	if !reflect.DeepEqual(c.Commands, want) {
		t.Errorf("Commands = %+v, want %+v", c.Commands, want)
	}
}

func TestLoadRejectsBadCommands(t *testing.T) {
	cases := map[string]string{
		"empty name":     "[[commands]]\nname = \"\"\ncommand = \"gitui\"\n",
		"space in name":  "[[commands]]\nname = \"my vcs\"\ncommand = \"gitui\"\n",
		"empty command":  "[[commands]]\nname = \"vcs\"\ncommand = \"  \"\n",
		"duplicate name": "[[commands]]\nname = \"vcs\"\ncommand = \"gitui\"\n[[commands]]\nname = \"vcs\"\ncommand = \"jjui\"\n",
	}
	for name, content := range cases {
		if _, err := Load(writeConfig(t, content)); err == nil {
			t.Errorf("%s: Load = nil error, want a validation error", name)
		}
	}
}

func TestLoadRejectsRemovedVCSEditor(t *testing.T) {
	_, err := Load(writeConfig(t, "vcs_editor = \"gitui\"\n"))
	if err == nil || !strings.Contains(err.Error(), "[[commands]]") {
		t.Errorf("Load(vcs_editor) = %v, want an error pointing at [[commands]]", err)
	}
}

// TestOrgKeywordsSplitsActiveAndDone checks the keyword set handed to the
// org parser: an unconfigured Config gives the same set as
// org.DefaultKeywords (the two packages each list the built-in set), and
// configured keywords replace it, split by Done.
func TestOrgKeywordsSplitsActiveAndDone(t *testing.T) {
	if got, want := (Config{}).OrgKeywords(), org.DefaultKeywords(); !reflect.DeepEqual(got, want) {
		t.Errorf("unconfigured OrgKeywords = %+v, want org.DefaultKeywords %+v", got, want)
	}
	c := Config{Keywords: []KeywordConfig{{Name: "TRIAGE"}, {Name: "SHIPPED", Done: true}}}
	if got, want := c.OrgKeywords(), org.NewKeywords([]string{"TRIAGE"}, []string{"SHIPPED"}); !reflect.DeepEqual(got, want) {
		t.Errorf("OrgKeywords = %+v, want %+v", got, want)
	}
}

func TestDurationString(t *testing.T) {
	for d, want := range map[time.Duration]string{
		5 * time.Minute:                "5m",
		24 * time.Hour:                 "24h",
		90 * time.Minute:               "1h30m",
		30 * time.Second:               "30s",
		2*time.Minute + 30*time.Second: "2m30s",
	} {
		if got := Duration(d).String(); got != want {
			t.Errorf("Duration(%v).String() = %q, want %q", d, got, want)
		}
	}
}

func TestLoadRejectsUnknownDefaultView(t *testing.T) {
	for _, v := range []string{"help", "config", "log", "../up", "/abs"} {
		path := writeConfig(t, fmt.Sprintf("default_view = %q\n", v))
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "default_view") {
			t.Errorf("Load(default_view = %q) error = %v, want one naming default_view", v, err)
		}
	}
	for _, v := range StartViews {
		path := writeConfig(t, fmt.Sprintf("default_view = %q\n", v))
		if _, err := Load(path); err != nil {
			t.Errorf("Load(default_view = %q) = %v, want nil", v, err)
		}
	}
}

func TestCheckDefaultViewPath(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "projects", "house.org"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for v, ok := range map[string]bool{
		"agenda": true, "": true, ".": true, "projects": true, "projects/": true,
		"projects/house": true, "projects/house.org": true,
		"nope": false, "outline": false, "projects/house.org.org": false,
	} {
		c := Config{DefaultView: v}
		if err := c.CheckDefaultViewPath(dir); (err == nil) != ok {
			t.Errorf("CheckDefaultViewPath(%q) = %v, want ok %v", v, err, ok)
		}
	}
}

func TestLoadRejectsBadHideClosedAfter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("hide_closed_after = \"five minutes\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("Load accepted a hide_closed_after that isn't a duration")
	}
}

func TestLoadRejectsHideClosedAfterHours(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("hide_closed_after_hours = 24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "hide_closed_after") {
		t.Errorf("Load(hide_closed_after_hours) = %v, want an error pointing at hide_closed_after", err)
	}
}
