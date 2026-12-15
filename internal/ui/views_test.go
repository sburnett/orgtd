package ui

import (
	"strings"
	"testing"

	"github.com/sburnett/orgtd/internal/config"
)

// TestEveryViewHasACompleteSpec guards the registry itself: a view added to
// the viewKind enum without a viewSpec (or with a duplicate command) would
// otherwise only fail at runtime, as a nil-function panic the first time
// someone opens it.
func TestEveryViewHasACompleteSpec(t *testing.T) {
	seen := map[string]viewKind{}
	for k := range viewSpecs {
		spec := viewSpecs[k]
		if spec.build == nil {
			t.Errorf("view %d has no build function", k)
		}
		if spec.command == "" {
			if viewKind(k) != pathView {
				t.Errorf("view %d has no command", k)
			}
			continue // pathView is opened by :edit, not a command of its own
		}
		if prev, dup := seen[spec.command]; dup {
			t.Errorf("views %d and %d share the command %q", prev, k, spec.command)
		}
		seen[spec.command] = viewKind(k)
	}
	if len(seen) != int(numViews)-1 {
		t.Errorf("registry has %d distinct commands, want %d (one per view but pathView)", len(seen), numViews-1)
	}
}

// TestViewCommandsOpenTheirViews checks the ":command" → view routing for
// every view, through the real command line rather than the registry
// lookup, so a spec whose command or open hook is wrong is caught.
func TestViewCommandsOpenTheirViews(t *testing.T) {
	for k := range viewSpecs {
		kind := viewKind(k)
		if kind == pathView {
			continue // see TestEditOpens*
		}
		m := New(loadFixture(t))
		m = typeKeys(m, ":"+viewSpecs[k].command)
		m = sendKey(m, "enter")
		if m.view != kind {
			t.Errorf(":%s left view = %d, want %d (message %q)", viewSpecs[k].command, m.view, kind, m.message)
		}
	}
}

// TestViewCommandsAreTabCompletable checks that every view's command is
// offered by command-mode completion — it's derived from the registry, so
// a view can't be added and forgotten there.
func TestViewCommandsAreTabCompletable(t *testing.T) {
	names := strings.Join(commandNames(), " ")
	for k := range viewSpecs {
		if viewKind(k) == pathView {
			continue
		}
		if !strings.Contains(" "+names+" ", " "+viewSpecs[k].command+" ") {
			t.Errorf("commandNames() lacks %q", viewSpecs[k].command)
		}
	}
}

// TestStatusLineLabelsComeFromTheSpec covers the status line's place
// label: the workspace directory for the outline-like views, the view's
// own label for the rest.
func TestStatusLineLabelsComeFromTheSpec(t *testing.T) {
	m := New(loadFixture(t))
	if line := m.normalStatusLine(); !strings.Contains(line, m.ws.Dir) {
		t.Errorf("outline status line = %q, want the directory", line)
	}
	m.switchToView(agendaView)
	if line := m.normalStatusLine(); !strings.Contains(line, " agenda ") {
		t.Errorf("agenda status line = %q, want the agenda label", line)
	}
}

// TestEnterUsesTheViewsEnterHook checks Enter is dispatched per view: it
// jumps to the source in agenda view, and does nothing in a view with no
// enter hook (the outline).
func TestEnterUsesTheViewsEnterHook(t *testing.T) {
	m := New(loadFixture(t))
	m = sendKey(m, "j")
	cursor := m.cursor
	m = sendKey(m, "enter")
	if m.view != pathView || m.cursor != cursor {
		t.Errorf("Enter in the outline changed view/cursor: view=%d cursor=%d, want unchanged", m.view, m.cursor)
	}
}

func TestNewOpensConfiguredDefaultView(t *testing.T) {
	for _, tc := range []struct {
		defaultView string
		want        viewKind
	}{
		{"", pathView}, // no WithConfig: tests' own default
		{"agenda", agendaView},
		{".", pathView},
		{"tags", tagsView},
		{"calendar", calendarView},
	} {
		ws := agendaFixture(t, "* NEXT Do it\n")
		var m Model
		if tc.defaultView == "" {
			m = New(ws)
		} else {
			cfg := config.Default()
			cfg.DefaultView = tc.defaultView
			m = New(ws, WithConfig(cfg))
		}
		if m.view != tc.want {
			t.Errorf("default_view %q: view = %v, want %v", tc.defaultView, m.view, tc.want)
		}
		if len(m.jumpList) != 0 {
			t.Errorf("default_view %q: jump list = %+v, want empty at startup", tc.defaultView, m.jumpList)
		}
	}
}

func TestBuiltInDefaultViewIsAgenda(t *testing.T) {
	m := New(agendaFixture(t, "* NEXT Do it\n"), WithConfig(config.Default()))
	if m.view != agendaView {
		t.Errorf("view = %v, want agendaView", m.view)
	}
}

// TestStartViewsAreViews keeps config.StartViews, which validates
// default_view, in step with the views' own commands.
func TestStartViewsAreViews(t *testing.T) {
	for _, name := range config.StartViews {
		if _, spec := viewForCommand(name); spec == nil {
			t.Errorf("config.StartViews lists %q, which isn't a view's command", name)
		}
	}
}
