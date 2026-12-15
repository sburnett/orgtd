package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sburnett/orgtd/internal/org"
)

func twoFileWorkspace() (*Workspace, *org.File, *org.File) {
	child := &org.Headline{Level: 2, Title: "child"}
	a1 := &org.Headline{Level: 1, Title: "a1", Children: []*org.Headline{child}}
	child.Parent = a1
	a2 := &org.Headline{Level: 1, Title: "a2"}
	b1 := &org.Headline{Level: 1, Title: "b1"}
	fa := &org.File{Path: "a.org", Headlines: []*org.Headline{a1, a2}}
	fb := &org.File{Path: "b.org", Headlines: []*org.Headline{b1}}
	return &Workspace{Files: []*org.File{fa, fb}}, fa, fb
}

func TestFileOfFindsTheFileForTopLevelAndNestedHeadlines(t *testing.T) {
	ws, fa, fb := twoFileWorkspace()
	if got := ws.FileOf(fa.Headlines[1]); got != fa {
		t.Errorf("FileOf(a2) = %v, want a.org", got)
	}
	if got := ws.FileOf(fa.Headlines[0].Children[0]); got != fa {
		t.Errorf("FileOf(nested child of a1) = %v, want a.org", got)
	}
	if got := ws.FileOf(fb.Headlines[0]); got != fb {
		t.Errorf("FileOf(b1) = %v, want b.org", got)
	}
}

func TestFileOfIsNilForAHeadlineInNoLoadedFile(t *testing.T) {
	ws, _, _ := twoFileWorkspace()
	if got := ws.FileOf(&org.Headline{Level: 1, Title: "orphan"}); got != nil {
		t.Errorf("FileOf(orphan) = %v, want nil", got)
	}
}

func TestLocateReturnsFileParentAndIndex(t *testing.T) {
	ws, fa, _ := twoFileWorkspace()
	a1 := fa.Headlines[0]

	if f, parent, idx := ws.Locate(fa.Headlines[1]); f != fa || parent != nil || idx != 1 {
		t.Errorf("Locate(a2) = (%v, %v, %d), want (a.org, nil, 1)", f, parent, idx)
	}
	if f, parent, idx := ws.Locate(a1.Children[0]); f != fa || parent != a1 || idx != 0 {
		t.Errorf("Locate(child) = (%v, %v, %d), want (a.org, a1, 0)", f, parent, idx)
	}
}

// A headline whose file can't be found must not crash Locate (the bug
// that once took down every edit session on a stale reference): a
// top-level one has nowhere to be looked up, a nested one is still found
// through its parent.
func TestLocateToleratesDetachedHeadlines(t *testing.T) {
	ws, _, _ := twoFileWorkspace()

	orphan := &org.Headline{Level: 1, Title: "orphan"}
	if f, parent, idx := ws.Locate(orphan); f != nil || parent != nil || idx != -1 {
		t.Errorf("Locate(orphan) = (%v, %v, %d), want (nil, nil, -1)", f, parent, idx)
	}

	parent := &org.Headline{Level: 1, Title: "detached parent"}
	child := &org.Headline{Level: 2, Title: "detached child", Parent: parent}
	parent.Children = []*org.Headline{child}
	if f, p, idx := ws.Locate(child); f != nil || p != parent || idx != 0 {
		t.Errorf("Locate(detached child) = (%v, %v, %d), want (nil, parent, 0)", f, p, idx)
	}
}

func writeOrgFiles(t *testing.T, dir string, paths ...string) {
	t.Helper()
	for _, p := range paths {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("* hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func loadedRels(ws *Workspace) string {
	var got []string
	for _, f := range ws.Files {
		got = append(got, ws.Rel(f))
	}
	return strings.Join(got, " ")
}

func TestLoadScansSubdirectoriesRecursively(t *testing.T) {
	dir := t.TempDir()
	writeOrgFiles(t, dir,
		"a.org", ".calendar.org", "reference/r.org", "reference/deeper/x.org", "other/y.org",
		"notes.txt", ".git/z.org", ".hidden/h.org", "scratch/2026/01/02/buf.org", "reference/.#r.org")
	ws, err := Load(dir, org.DefaultKeywords(), NewFilter(dir, nil, filepath.Join(dir, "scratch")))
	if err != nil {
		t.Fatal(err)
	}
	want := ".calendar.org a.org other/y.org reference/deeper/x.org reference/r.org"
	if got := loadedRels(ws); got != want {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestLoadWorksWithNoSubdirectories(t *testing.T) {
	dir := t.TempDir()
	writeOrgFiles(t, dir, "a.org")
	ws, err := Load(dir, org.DefaultKeywords(), Filter{})
	if err != nil || len(ws.Files) != 1 {
		t.Fatalf("Load = %v files, err %v; want 1 file, nil", len(ws.Files), err)
	}
}

func TestLoadFollowsSymlinkedFiles(t *testing.T) {
	dir := t.TempDir()
	writeOrgFiles(t, dir, "elsewhere/real.txt")
	if err := os.Symlink(filepath.Join(dir, "elsewhere", "real.txt"), filepath.Join(dir, "link.org")); err != nil {
		t.Fatal(err)
	}
	ws, err := Load(dir, org.DefaultKeywords(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if got := loadedRels(ws); got != "link.org" {
		t.Errorf("files = %q, want link.org", got)
	}
}

func TestNewFilterIgnoresAScratchDirOutsideTheOrgDir(t *testing.T) {
	f := NewFilter("/org", nil, "/elsewhere/scratch", "/org", "/org/s")
	if len(f.Skip) != 1 || f.Skip[0] != "s" {
		t.Errorf("Skip = %q, want [s]", f.Skip)
	}
}

func TestLoadSkipsIgnoredFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "reference"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Dangling symlinks: reading any of these would fail the whole Load.
	for _, name := range []string{"archive-2020.org", "old.org", "reference/archive.org"} {
		if err := os.Symlink("missing", filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "work.org"), []byte("* TODO Work\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := Load(dir, org.DefaultKeywords(), Filter{Ignore: []string{"archive*.org", "old.org"}})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(ws.Files) != 1 || filepath.Base(ws.Files[0].Path) != "work.org" {
		t.Errorf("Files = %v, want only work.org", ws.Files)
	}
}

func TestLoadRejectsMalformedIgnorePattern(t *testing.T) {
	if _, err := Load(t.TempDir(), org.DefaultKeywords(), Filter{Ignore: []string{"["}}); err == nil {
		t.Error("Load with a malformed pattern = nil error, want one")
	}
}

func TestIsNamedMatchesOnlyTheTopLevelFile(t *testing.T) {
	ws := &Workspace{Dir: "/org"}
	top := &org.File{Path: "/org/inbox.org"}
	ref := &org.File{Path: "/org/reference/inbox.org"}
	if !ws.IsNamed(top, "inbox.org") {
		t.Error("IsNamed(/org/inbox.org) = false, want true")
	}
	if ws.IsNamed(ref, "inbox.org") {
		t.Error("IsNamed(/org/reference/inbox.org) = true, want false")
	}
}
