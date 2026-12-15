package ui

import (
	"path/filepath"

	"github.com/sburnett/orgtd/internal/org"
	"github.com/sburnett/orgtd/internal/workspace"
)

// fixtureWorkspace returns a workspace over dir holding files, first
// moving any file whose path is relative into dir (agenda.org becomes
// dir/agenda.org), as a loaded workspace's files always are: the folder
// views list a file by where it sits under the workspace directory (see
// scopeShows), so one outside it would show nowhere.
func fixtureWorkspace(dir string, files []*org.File) *workspace.Workspace {
	for _, f := range files {
		if !filepath.IsAbs(f.Path) && dir != "" {
			if rel, err := filepath.Rel(dir, f.Path); err != nil || rel == ".." || len(rel) > 2 && rel[:3] == "../" {
				f.Path = filepath.Join(dir, f.Path)
			}
		}
	}
	return &workspace.Workspace{Dir: dir, Files: files}
}
