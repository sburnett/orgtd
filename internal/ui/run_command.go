package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/sburnett/orgtd/internal/config"
	"github.com/sburnett/orgtd/internal/execlog"
	"github.com/sburnett/orgtd/internal/extprog"
)

// runFinishedMsg reports that the program launched by startRun has exited.
type runFinishedMsg struct {
	name        string    // the [[commands]] entry's name, for messages
	cmd         *exec.Cmd // for execlog.LogCompleted
	err         error
	contextFile string // the $ORGTD_CONTEXT file to remove, if any
}

// customCommand returns the [[commands]] entry called name, or nil.
func (m *Model) customCommand(name string) *config.CommandConfig {
	for i := range m.cfg.Commands {
		if m.cfg.Commands[i].Name == name {
			return &m.cfg.Commands[i]
		}
	}
	return nil
}

// customCommandNames lists every [[commands]] entry's name, in config
// order.
func (m *Model) customCommandNames() []string {
	names := make([]string, len(m.cfg.Commands))
	for i, c := range m.cfg.Commands {
		names[i] = c.Name
	}
	return names
}

// completeRunArg is ":run"'s Tab completion: the configured command
// names starting with partial. Only the name is completed, not the
// arguments after it.
func (m *Model) completeRunArg(partial string) []string {
	if strings.ContainsAny(partial, " \t") {
		return nil
	}
	var matches []string
	for _, n := range m.customCommandNames() {
		if strings.HasPrefix(n, partial) {
			matches = append(matches, n)
		}
	}
	return matches
}

// startRun runs ":run <name> [args...]": save every file with unsaved
// changes, hand the terminal to the [[commands]] entry called name
// (gitui, jjui, a sync script, ...) running in the org directory, then,
// once it exits, reload whatever it changed on disk (see finishRun). With
// unsaved changes it first asks, in confirmMode, before saving them;
// declining runs nothing (see updateConfirmMode). See prepareRun for
// everything up to the launch.
func (m *Model) startRun(line string) tea.Cmd {
	name, _, _, ok := m.lookupRun(line)
	if !ok {
		m.commandSelection = nil
		return nil
	}
	var unsaved []string
	for _, f := range m.ws.Files {
		if m.unsaved(f) {
			unsaved = append(unsaved, m.relPath(f))
		}
	}
	if len(unsaved) == 0 {
		return m.launchRun(line)
	}
	// commandSelection is kept for the launch, should the user accept.
	m.mode = confirmMode
	m.pendingRun = line
	m.confirmMessage = fmt.Sprintf("Save %s and run %s? [y/N]", strings.Join(unsaved, ", "), name)
	return nil
}

// launchRun saves, then launches the command: startRun once there's
// nothing left to ask.
func (m *Model) launchRun(line string) tea.Cmd {
	name, cmd, contextFile, ok := m.prepareRun(line)
	if !ok {
		return nil
	}
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return runFinishedMsg{name: name, cmd: cmd, err: err, contextFile: contextFile}
	})
}

// lookupRun splits a ":run" line into the command's name and the
// arguments after it, and finds its [[commands]] entry. It refuses (ok
// false, with m.message saying why) if there's no name, no such command,
// or the command is empty — all before anything is saved or asked.
func (m *Model) lookupRun(line string) (name, args string, c *config.CommandConfig, ok bool) {
	name, args, _ = strings.Cut(strings.TrimSpace(line), " ")
	available := "none configured — add a [[commands]] table to the config file"
	if names := m.customCommandNames(); len(names) > 0 {
		available = "available: " + strings.Join(names, ", ")
	}
	if name == "" {
		m.message = "Usage: :run <name> [args...] (" + available + ")"
		return name, args, nil, false
	}
	c = m.customCommand(name)
	if c == nil {
		m.message = fmt.Sprintf("No command named %q (%s)", name, available)
		return name, args, nil, false
	}
	if len(extprog.ParseCommand(c.Command)) == 0 {
		m.message = fmt.Sprintf("Command %q is empty", name)
		return name, args, nil, false
	}
	return name, args, c, true
}

// prepareRun does all of startRun but the asking and the launch, returning the command
// to run, ready to start, and the $ORGTD_CONTEXT file it was given ("" if
// none), which the caller removes once it exits. It refuses (ok false,
// with m.message saying why) if no such command is configured or if the
// save fails — including when a file changed on disk, since the program
// would then see a state that doesn't match what orgtd is showing.
// Arguments after the name (split shell-style) are appended to the
// command's own. A command with context = true also gets the entries
// :run applies to (see runTargets) as ORGTD_* environment variables and
// in a JSON file named by $ORGTD_CONTEXT.
func (m *Model) prepareRun(line string) (name string, cmd *exec.Cmd, contextFile string, ok bool) {
	targets := m.runTargets()
	m.commandSelection = nil
	name, args, c, ok := m.lookupRun(line)
	if !ok {
		return name, nil, "", false
	}
	fields := extprog.ParseCommand(c.Command)
	// The save can replace a file's headlines — merging in another
	// instance's changes, or reloading a file the branch changed — so
	// the targets are found again afterwards by where they sit.
	anchors := make([]entryAnchor, len(targets))
	for i, h := range targets {
		anchors[i] = anchorIn(m.ws.FileOf(h), h)
	}
	msg, saved := m.writeAllResult(false)
	if !saved {
		m.message = msg
		return name, nil, "", false
	}
	fields = append(fields, extprog.ParseCommand(args)...)
	cmd = exec.Command(fields[0], fields[1:]...)
	cmd.Dir = m.ws.Dir
	cmd.Env = runBaseEnv(c.Context)
	if c.Context {
		for i, a := range anchors {
			h := m.findEntry(a)
			if h == nil {
				m.message = fmt.Sprintf("%s; not running %s: %q can't be found after the save", msg, name, targets[i].Title)
				return name, nil, "", false
			}
			targets[i] = h
		}
		// Built only now, after the save, so line numbers match the disk.
		ctx := m.buildRunContext(targets)
		path, err := writeRunContext(ctx)
		if err != nil {
			m.message = fmt.Sprintf("Not running %s: %v", name, err)
			return name, nil, "", false
		}
		contextFile = path
		cmd.Env = append(append(cmd.Env, ctx.env()...), "ORGTD_CONTEXT="+path)
	}
	return name, cmd, contextFile, true
}

// finishRun commits whatever the command changed (see
// gitstore.CommitOutsideEdits — a sync script's pull moves the branch
// itself, a hand edit leaves files changed on disk) and reloads every
// file that changed, discarding each one's undo history and marks as :e!
// does. The cursor stays on the same entry if it's still there.
func (m Model) finishRun(msg runFinishedMsg) (tea.Model, tea.Cmd) {
	execlog.LogCompleted(m.execLog, msg.cmd, msg.err)
	if msg.contextFile != "" {
		os.Remove(msg.contextFile)
	}

	var reloaded, behind []string
	var syncErr error
	if store, err := m.gitStore(); err != nil {
		syncErr = err
	} else if res, err := store.CommitOutsideEdits(); err != nil {
		syncErr = err
	} else {
		reloaded, behind = m.reloadChanged(res.Head, res.Files, nil)
	}
	m.rebuildRows()
	m.recomputeDirty()

	var parts []string
	if msg.err != nil {
		parts = append(parts, fmt.Sprintf("%s exited with an error: %v", msg.name, msg.err))
	}
	if len(reloaded) > 0 {
		parts = append(parts, "Reloaded "+strings.Join(reloaded, ", "))
	}
	if len(behind) > 0 {
		parts = append(parts, strings.Join(behind, ", ")+" changed while "+msg.name+" was running — :w merges")
	}
	if syncErr != nil {
		parts = append(parts, "Could not pick up changes: "+syncErr.Error())
	}
	m.message = strings.Join(parts, "; ")
	return m, nil
}
