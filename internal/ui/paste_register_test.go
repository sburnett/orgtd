package ui

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestRegisterPasteTextIsEachEntryAsCtrlGShowsIt(t *testing.T) {
	m := New(agendaFixture(t, "* Parent\n** TODO First\n   some body\n*** Child\n** Second\n"))
	m.cursor = findRow(t, m, "First")
	m = typeKeys(m, `"ayy`)
	m.cursor = findRow(t, m, "Second")
	m = typeKeys(m, `"Ayy`) // appends, and the unnamed register gets both

	// Bullet-free and dedented like ctrl-g's buffer, children left out.
	want := "TODO First\nsome body\nSecond"
	if got := m.registerPasteText(); got != want {
		t.Errorf("registerPasteText() = %q, want %q", got, want)
	}
}

func TestWritePasteFileForVimWithFullRegister(t *testing.T) {
	m := New(agendaFixture(t, "* TODO Yanked\n* Other\n"), WithEditor("vim"))
	m.cursor = findRow(t, m, "Yanked")
	m = typeKeys(m, `yy`)

	scratch := filepath.Join(t.TempDir(), "10-00-00.000000000.org")
	got := m.writePasteFile(scratch)
	if want := filepath.Join(filepath.Dir(scratch), "10-00-00.000000000.paste.txt"); got != want {
		t.Fatalf("writePasteFile() = %q, want %q", got, want)
	}
	data, err := os.ReadFile(got)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(data) != "TODO Yanked\n" {
		t.Errorf("paste file = %q, want %q", data, "TODO Yanked\n")
	}

	// finishEdit removes it once the editor exits, even on an error.
	updated, _ := m.Update(editFinishedMsg{path: "/nonexistent", pasteFile: got, target: m.currentHeadline(), err: errors.New("boom")})
	_ = updated
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Errorf("paste file still exists after the editor exited (stat err %v)", err)
	}
}

func TestWritePasteFileSkipsEmptyRegisterAndOtherEditors(t *testing.T) {
	dir := t.TempDir()
	scratch := filepath.Join(dir, "x.org")

	m := New(agendaFixture(t, "* TODO Yanked\n"), WithEditor("nvim"))
	if got := m.writePasteFile(scratch); got != "" {
		t.Errorf("empty register: writePasteFile() = %q, want \"\"", got)
	}

	m = New(agendaFixture(t, "* TODO Yanked\n"), WithEditor("emacsclient -t"))
	m.cursor = findRow(t, m, "Yanked")
	m = typeKeys(m, `yy`)
	if got := m.writePasteFile(scratch); got != "" {
		t.Errorf("emacs: writePasteFile() = %q, want \"\"", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("files written anyway: %v", entries)
	}
}
