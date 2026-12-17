# orgtd Design Document

This document describes how orgtd is **actually built**: its packages, its
data flow, and the invariants the code relies on. For what the program
*does* from a user's point of view (keys, commands, views, config), the
source of truth is [README.md](README.md). For the original vision, see
[CONCEPT.md](CONCEPT.md) — some of it was never built (see §10).

Keep this file current: when you move code between packages or change an
invariant listed here, update it in the same commit.

## 1. Overview

orgtd is a Go terminal UI (Bubble Tea) for a GTD workflow over plain
`.org` files. It loads every `.org` file in one directory into memory,
lets you navigate/edit/reorganize the outline with vim-flavored keys,
computes several derived views (agenda, calendar, tags, review), and can
sync Google Calendar events into one of the org files.

## 2. Goals & Non-Goals

**Goals**
- A single, opinionated GTD workflow, not a general org-mode client.
- Files stay valid org-mode; Emacs can open and edit them at any time.
- The UI never blocks on slow work (network, `git push`, external
  formatters) — those run as `tea.Cmd`s and report back by message.
- Vim-flavored modal keys operating on whole outline entries, not
  characters or lines.

**Non-goals**
- Arbitrary org syntax (tables, babel, LaTeX...). It is preserved as
  opaque body text but never generated or interpreted.
- Write access to Google services (the integration is read-only).
- Syncing the org directory itself between machines (push/pull stay a
  manual or `:run` job), or watching the working tree for external
  changes (orgtd polls the main branch instead; see §6).

## 3. Package map

```
readme.go             embeds README.md for :help (package orgtd)
cmd/orgtd/            main: flags + config + env → settings → ui.New. Wiring only.
internal/config/      TOML config file schema and loading (no precedence logic)
internal/org/         org data model, parser, renderer, deep clone
internal/meetings/      calendar meetings and how entries link to them (pure; cached Index)
internal/extprog/      editor command building and URL formatter running (user-configured programs)
internal/execlog/      logged subprocess runner + the timeline :log shows
internal/orgdate/     pure date logic: typed-date parsing, timestamp/repeater parsing and math
internal/workspace/   loads a directory of .org files
internal/agenda/      pure agenda computation: date sections and Next Actions (shared with mobilecore)
internal/capture/     renders a captured item as org text; raw-byte append (shared by gC and the phone)
internal/capturequeue/ the phone's pending-capture queue (captures.json) and share-extension import
internal/atomicfile/  atomic, fsynced file replacement (temp file + rename), shared by all writers
internal/merge3/      line-based three-way merge (diff3) with conflict markers; pure
internal/gitstore/    the desktop's go-git layer: saves as merged commits on main (see §6)
internal/gitsync/     the phone's go-git layer: clone, fetch, rebuild "mobile", push with lease
internal/ui/          the Bubble Tea application (nearly all behavior; see §5)
mobilecore/           gomobile facade for the iOS app (see ios/DESIGN.md)
ios/                  the SwiftUI app and share extension (Xcode project)
internal/calendarsync/ turns Google Calendar events into an *org.File
internal/gcal/        thin Google Calendar API client + OAuth installed-app flow
scripts/              example URL-formatter script
testdata/orgdir/      fixture workspace used by ui tests
```

Dependency direction (no cycles, keep it this way):

```
cmd/orgtd → ui → calendarsync → gcal
              ↘ gitstore → merge3
              ↘ workspace → org
              ↘ orgdate → org
              ↘ meetings → org
              ↘ extprog → execlog, org
              ↘ execlog
              ↘ org
cmd/orgtd → config, workspace, gitstore
ui → agenda → config, orgdate, workspace
ui → capture → orgdate, org
mobilecore → gitsync → capturequeue → capture
           ↘ agenda, config, workspace, org, orgdate
```

The desktop never imports `gitsync`, `capturequeue` or `mobilecore`
(outside a test pinning the `mobile` branch name); its git layer is
`gitstore`. `gitstore` and `merge3` know nothing about
the UI or the org format: files are bytes named by relative path.

`org` and `gcal` know nothing about the UI. `calendarsync` knows org and
gcal but not the UI. Only `ui` knows about everything.

### internal/org

- `Headline` is a tree node: `Level`, `Keyword`, `Priority`, `Title`,
  `Tags`, `Scheduled`/`Deadline`/`Closed` (`*Timestamp`, which keeps only
  the raw text between brackets), `Properties` + `PropertyOrder`, `Body`
  (raw lines), `Parent`, `Children`.
- `File` is `Path`, `Preamble` (raw lines before the first headline) and
  top-level `Headlines`.
- `Parse`/`ParseFile` build the tree; `RenderFile`/`RenderHeadline`/
  `RenderEntry` serialize it. Saving is `internal/gitstore`'s job (§6).
- **Tree edits go through `org.Siblings`** (`tree.go`): one ordered list of
  headlines — a parent's children, or a file's top level — with `IndexOf`,
  `Splice` (builds a new slice, so undo records holding the old one stay
  valid), `NearestTo` and `Neighbors`. `File.Move` reparents a subtree and
  shifts its levels; `Headline.ShiftLevel`, `org.Topmost`,
  `SetOrDeleteProperty`/`RestoreProperty`, `TrimmedBody`, `ParseLinks`,
  and `DedentEntry`/`IndentEntry` (the editor buffer's bullet-free form)
  live here too. Nothing in `org` knows about the UI, undo, or a workspace.
- TODO keywords are an `org.Keywords` value (active and done names), passed to every `Parse`/`ParseFile`/`ParseContent` and to whatever asks whether a state is done (`Keywords.IsDone`). There's no package-level keyword state: callers build the set from the resolved config with `config.Config.OrgKeywords` (the desktop once in `cmd/orgtd` and `ui.New`, the phone from the checkout's `.orgtd.toml` in `mobilecore` and in `gitsync`'s replay of queued changes); `org.DefaultKeywords` is the built-in set.

**Unedited entries round-trip byte-exactly; edited ones are regenerated.**
Body text and preamble are stored as raw lines. `Parse` also keeps each
headline's own source text (`src`) and what `writeHeadlineFields`
rendered for it then (`srcFields`); `RenderFile` writes `src` whenever
the headline still renders to `srcFields`. This tells whether an entry is
unedited without tracking every place that edits one. Anything that
changes the rendering (keyword, level, tags, planning, properties, body,
even a `Timestamp` edited in place through a shared pointer) makes the
entry regenerate from its fields, which loses what the parser doesn't
model (text after a planning timestamp, `<a>--<b>` ranges, duplicate
properties, a drawer placed after body text, spacing). `CloneHeadline`
copies both fields. `RenderHeadline`/`RenderEntry` always regenerate,
since they feed edit buffers and `gitsync`'s entry hashes.

### internal/workspace

`Load(dir, kw, filter)` parses every `*.org` file under `dir`, at any
depth, that the `Filter` includes, sorted by path. `Filter` (built by
`config.WorkspaceFilter`) leaves out `outline_ignore_files` matches,
Emacs lock files, and anything inside a dot-directory or the scratch
directory; dotfiles themselves are included (the UI hides them from its
folder views). `gitstore` manages exactly the same set of paths, through
the same `Filter`. Files in subfolders are ordinary `*org.File`s in
`Files`, so editing, undo, dirty tracking, and `:w` need no special
casing; `Rel(f)` gives a file's slash-separated path in the workspace. There is no file watching: the directory is read once at
startup; later changes arrive through the git layer (§6).
`FileOf(h)` and `Locate(h)` find which file, parent and index a headline
sits at.

### internal/calendarsync and internal/gcal

`calendarsync.Sync` authenticates (`gcal.HTTPClient`: token cached in the
OS keychain via go-keyring, browser consent flow if absent), lists events
in a window, and returns a freshly built `*org.File` (`BuildFile`). It
**never touches disk** — the UI writes the file and swaps it into the
workspace. Each event becomes a headline carrying `GCAL_*` properties
(§7). `gcal` is org-agnostic.

### cmd/orgtd and internal/config

**There is one settings value: `config.Config`.** `config` declares the
schema (it's also the TOML file's shape), loads it (`config.Load`), and
owns the built-in defaults (`config.Default`, `Config.ApplyDefaults`).
`main.go` registers the flags (`defineFlags`), loads the user's file,
resolves the org directory first (`resolveOrgDir`: flag > `$ORGTD_DIR` >
config file > default), then loads the org directory's committed
`.orgtd.toml` (`config.LoadRepo`, which drops machine-local keys with
warnings), and `resolveLayers` (settings.go) overlays — flag >
`$ORGTD_DIR` (for `dir` only) > user config file > repo file > default —
into one fully resolved `Config`, which goes to `ui.New` as
`ui.WithConfig(cfg)` and lives on the model as `m.cfg`. Layering is
generic (`config.Overlay`, reflection over the toml tags: a non-zero
value overrides, sections merge key by key), and records a
`config.Sources` map that `:config` shows (`ui.WithConfigSources`).
Precedence rules are documented in README ("Config file"). The iOS core
reads only the repo layer plus defaults.

## 4. Runtime model

Bubble Tea: `Model`, `Update`, `View`.

- **The org tree in `Workspace` is the single in-memory source of truth.**
  Every edit mutates it immediately; nothing touches disk until `:w`
  (`writeAllResult` → `saveFiles` → `gitstore.Save`; see §6). This is deliberately
  *not* the "flush every mutation" model the original design proposed.
- **Undo** is one global stack of `undoAction`s (`undo.go`). Each action
  knows how to `apply`/`revert` itself, which `file()` it touches, and
  which headlines are `affected()`. The stack, its position and each
  file's save point live in `m.history`, an `undoHistory`
  (`undo_history.go`), which only does the bookkeeping: the Model applies
  or reverts an action and tells the history which way it moved, so the
  history is unit-tested with stand-in actions. **Dirty state is
  derived**, never set by hand: `recomputeDirty` asks the history which
  files differ from their save points (each file's applied-action count
  against its count at last write, plus save points stranded on discarded
  redo history). So undoing back to the saved point makes a file clean
  again. Any new edit *must* go through
  `pushUndo` (or a variant) to be undoable and to mark the file dirty.
  One action isn't an edit to a file's contents: `newFileAction`
  (`edit_file.go`), `:edit` creating a file, whose revert takes the file
  out of `m.ws.Files`. Its save point counts it, so a new file reads as
  clean; it places the cursor itself after undo/redo (`focuser`), since
  its target is a file row or the view `:edit` was typed in; and it
  leaves the history when the file is saved (`Model.markSaved`) or
  dropped untouched (`dropUntouchedNewFiles`).
- **"Now" comes from `m.now()`, never `time.Now()`.** `Model.now` returns
  the injected clock (`WithClock`) or the real one, and everything
  time-dependent in `ui` — agenda buckets, `CREATED`/`CLOSED` stamps,
  relative deadline phrases, which meeting is in progress — asks it, so a
  test can run at a fixed moment. Packages below `ui` take `now` as a
  parameter. (`execlog` stamping its own entries is the one exception.)
- **Derived indexes are invalidated in `rebuildRows`.** The meetings
  index (`internal/meetings`, held in `m.meetings`) is a snapshot of every
  loaded file, built lazily and dropped by `rebuildRows`. The invariant
  that makes this safe: **every change to a file's contents (an
  `undoAction` apply/revert, a whole-file reload, a calendar sync) must
  be followed by `rebuildRows`** — which every such path already does,
  since the rows would be stale otherwise. If you add a path that mutates
  headlines without rebuilding rows, the meeting links shown in the
  gutter, agenda and calendar will go stale. Don't hold a
  `m.meetingIndex()` result across a mutation.
- **Headlines are identified by pointer.** `collapsed`, `marks`,
  `register`, `immutable`, `reviewTarget`, jump-list entries and
  undo actions all hold `*org.Headline`. Anything that replaces a file's
  tree wholesale (editing a whole file in `$EDITOR`, `:sync-calendar`)
  must call `clearRefsForFile` so no stale pointers survive. Undo/redo
  of structural edits relies on the same pointers being re-inserted.
- **Slow work runs as a `tea.Cmd`** that returns a message handled in
  `Update`: `:sync-calendar` (`syncCalendarMsg`), `:format-links`
  (`formatLinksMsg`), `:run` (`runFinishedMsg`: save, run a `[[commands]]` entry, reload changed files), the `$EDITOR`
  round trip (`editFinishedMsg`, `fileEditFinishedMsg`), `:resolve`'s
  merge tool (`resolveFinishedMsg`) and polling the main branch
  (`gitPollMsg`, every 2 s). While
  `:format-links` is in flight, affected entries are in `m.immutable` and
  every mutating command checks `refuseIfImmutable`/`filterImmutable`.
- **Not everything is async.** `:w` (a git commit and merge, through
  go-git), scratch-file
  writes and the live in-editor URL formatter run synchronously inside
  `Update`. They are fast in practice; if one ever isn't, convert it to a
  `tea.Cmd` following the `:run` pattern.
- **All external commands go through `internal/execlog`** (`execlog.Run`),
  which is what `:log` displays. New subprocess code
  should use it.

## 5. The UI package

`internal/ui` is where nearly all behavior lives, and it is structured
around one big `Model`. This section describes the structure as it is,
including its known weak points, so changes can be made deliberately.

### Files

| File | Responsibility |
|---|---|
| `model.go` | The `Model` struct, `New`, `Update` (mode dispatch), the `mode`/`viewKind` enums, confirm-mode handling, workspace file lookups |
| `options.go` | `WithConfig` (what `main` uses) and a few single-setting `With…` options, mostly for tests |
| `views.go` | The `viewKind`s and the `viewSpecs` registry — everything that varies per view |
| `row.go` | The `row` type and its `rowKind`s, `sameRow`, `rowSearchText` |
| `rows.go` | `rebuildRows` and the outline's row building (fold, hide-closed, body lines) |
| `nav.go`, `fold.go` | Cursor motions, viewport/scrolling; fold commands |
| `modes.go` | The `mode`s and the `modeSpecs` registry — each mode's key handler, prompt row, and info-buffer sections |
| `keymap.go` | The `keymap` type and the `normalKeys`/`visualKeys` tables: what every key and two-key chord does, and the dispatch (`runKey`) |
| `keys_normal.go`, `keys_visual.go` | Normal- and visual-mode entry points: the argument chords (`m<letter>`), counts, then the table lookup |
| `commands.go` | `:` command line: input, history, completion, `runCommand`, `:w`/`:wq` |
| `command_table.go` | `commandTable` (every non-view `:` command), lookup, and dispatch |
| `search.go` | `/` `?` `n` `N` incremental search and the search row space |
| `edit_ops.go` | Delete/yank/paste/promote/demote and bulk status changes |
| `registers.go` | Vim-style registers: the unnamed one, `0`-`9`, `a`-`z`/`A`-`Z`, the `_` black hole and the read-only `%`; storing a yank or delete, and the `"<register>` prefix (`runWithRegister`) |
| `status_picker.go`, `deadline.go`, `tag_prompt.go` | The `r`/`R`, `gd`, `gt` prompts |
| `closing_note.go` | `closingNoteMode`: the note the status picker asks for when a change completes an entry (`closesAny`), typed in place under each target, and recording it with the change (`withClosingNote`) |
| `editor.go` | `$EDITOR` round trip: scratch files, entry context, `finishEdit`, and `applyEditedEntry`, which insert mode shares (the command line itself is built by `internal/extprog`) |
| `insert_mode.go`, `insert_keyword.go`, `insert_timestamp.go`, `insert_tags.go`, `insert_meetings.go`, `insert_properties.go`, `insert_note.go`, `insert_fields.go`, `textbuf.go` | Insert mode: editing an entry's text in place (i/I/a/A/o/O/capture), drawn over its rows in the listing; the TODO keyword as a one-character slot set with the status picker's shortcuts; timestamps as one character each, changed through a `gd`-style date prompt; each tag as one character, edited in a tag area at the end of the first line; the meeting properties as one line of attached meetings, each one character, with a slot for attaching more (`gM`); a new property's name typed in its own slot, completed against the workspace's property names (`gS`); a closing note typed in place (`r`, or the keyword slot); Tab/Shift-Tab moving between those fields in text order; `textBuffer` is the line editor underneath |
| `edit_file.go` | `:edit`/`:e`: open a file or folder by its path in the org directory (pathView's scope), loading or creating a file as needed and focusing its header; drop a created file again once it is left untouched and unfocused (`dropUntouchedNewFiles`, run after every `Update`); `newFileAction`, the undo step for creating one; `:e!`; argument completion |
| `capture.go` | Inserting entries (`o`/`O`/`gC`/`gX`) and calendar-view capture |
| `urlformat.go`, `format_links.go` | Live URL formatting while editing; the `:format-links` batch (both run formatters through `internal/extprog`) |
| `gitsave.go` | The Model's side of §6: `gitState`, `:w` (`writeAllResult`/`saveFiles`), reloading what the main branch changed (`reloadChanged`, keeping the cursor via `cursorAnchor`), `:e!` from main (`reloadFromMain`), polling (`startPoll`/`pollCmd`/`finishPoll`), the status-line note |
| `resolve.go` | `:resolve` (conflicts to a scratch folder, `merge_tool`, saving the result) and `:recover` |
| `run_command.go`, `run_context.go` | `:run <name> [args...]`: save everything, run the named `[[commands]]` entry, commit and reload what it changed; with `context = true`, the cursor's entry or the visual selection (`commandSelection`) as `ORGTD_*` variables and a JSON file |
| `review.go`, `marks.go`, `jumplist.go` | `:review` target (the `%` register, toggled by `:review`), vim-style marks, ctrl-o/`gi` jump list and view switching |
| `style.go` | Color/icon resolution, text-width and highlight helpers |
| `render_rows.go` | Per-row rendering (gutter, outline/agenda/calendar/tags row flavors) |
| `row_layout.go` | Fitting an entry row to the width: sharing it between the title and metadata (tags, planning dates, place) in `allocateRow`, compact dates, and wrapping a long entry onto continuation rows |
| `session_tag.go` | The generated session tags shown on an entry with a `CLAUDE_SESSION` or `AGY_SESSION` property (`displayTags`), each drawn in its own color (`renderTagText`) |
| `hyperlink.go` | OSC 8 hyperlinks on http(s)/mailto org links, marked with a per-process nonce so `sanitizeTerminal` keeps only orgtd's own |
| `termsafe.go` | `sanitizeTerminal`, applied to `View`'s whole output: drops every escape sequence and control character from untrusted org text except SGR styling and orgtd's own hyperlinks |
| `windows.go` | `:split`/`:vsplit` windows: per-window state, the layout tree, `ctrl-w` commands, keeping inactive windows current, and drawing split screens |
| `view.go`, `info_buffer.go` | `View`, status line; the info buffer's sections and pinned register/marks |
| `info_views.go` | Rows for the read-only `:help`/`:config`/`:log` views |
| `meeting_index.go` | The cached `meetings.Index` (`m.meetingIndex()`) and its invalidation |
| `meeting_links.go` | Resolving an entry's calendar-meeting links for display |
| `undo.go` | `undoAction` types, undo/redo, dirty derivation, structural-edit helpers (`insertContext`, splice/reparent actions) |
| `undo_history.go` | `undoHistory`: the undo stack, its position and each file's save point, and which files and headlines differ from them |
| `agenda.go` | Agenda rows: the date sections and Next Actions come from `internal/agenda`; the Meetings section (items grouped under upcoming meetings, via the meetings index) is built here |
| `calendar.go`, `meeting_tags.go`, `tags.go`, `snippets.go` | The `:calendar`, `:meeting-tags`, `:tags` and `:snippets` views |
| `repeat.go` | Completing a repeating item (`+1w`, `++1w`, `.+1w`) |
| `sync_calendar.go` | `:sync-calendar` command and result application |
| `util.go` | Tiny shared helpers |

All of these are one package and share `Model`, so the file boundaries are
organizational, not enforced: any file can reach any `Model` field. See
"Known structural debt".

### Rows and views

`Model.rows` is the flat, visible listing; the cursor is an index into
it. `rebuildRows` repopulates it by calling the current view's `build`
function. **Everything that varies per view lives in one `viewSpec`** in
`views.go`'s `viewSpecs` table — its `:command`, status-line label, row
builder, whether its rows fold, the empty-state message, what Enter does,
any `open` preparation (calendar, diff), and info-buffer lines —
and the rest of the package asks the spec instead of switching on
`m.view`. The views are path (a file or folder — see below), agenda,
config, log, diff, help, calendar, meetingTags, tags and snippets. A `row` (`row.go`) carries a `kind`
(`rowHeadline`, `rowFile`, `rowBody`, `rowSection`, `rowText`,
`rowAgendaItem`, `rowMeetingHeader`, `rowCalendarEvent`,
`rowMeetingTagsRecord`, `rowCalendarLinked`, `rowTagsItem`,
`rowSnippetsItem`) that says
which of its fields apply and how it renders, searches and compares;
`row.go` documents each kind. Most per-entry commands
(`i`, `dd`, `r`, `gd`, marks) work in every headline-backed view because
they resolve the cursor row to its real `*org.Headline` via
`currentHeadline()` and operate on that, not on the row.

`searchRows` (the fully unfolded rows that search and the status line's
"item N/M" count scan) is cached per window in `window.search` until the
next `buildRows`, since the status line asks for it on every frame. It's a
pointer so `View`, which runs on a copy of the Model, can fill it.

Views that are derived (agenda, tags, calendar's linked items) show the
same headline pointer in more than one row; `sameRow` exists to tell
those rows apart (search `n`/`N` depends on it), which is why `row`
carries fields such as `meetingItemTitle` and `linkedFromEvent`.

**Files and folders.** `pathView` has no `:command`: `:edit` opens it
(`editFile`, `editTarget`) on a **scope** — a slash-separated path
relative to the org directory, kept per window in `window.scope` and per
jump-list entry, `"."` for the directory itself. A scope that's a file
shows that file; one that's a folder shows the files directly in it,
minus dotfiles and the special files (`scopeShows`, `hiddenInFolder`).
A single file is shown without its header row whenever it has an entry
to show (`window.headerless`), and `indentGuides` and body-line wrapping
then draw every level one step further left (`indentShift`).
Folders carry no meaning beyond that — every file is an ordinary task
file to the agenda, `:tags` and the rest. Whatever has to bring an entry
on screen when the current view may not list it (Enter from the agenda,
marks, `gc`, a capture, insert mode losing its target) calls
`showFileOf`, which switches to the folder of the entry's file
(`homeScope`) unless pathView already shows it.

Special files, by base name from config: the **inbox** file (capture
target, `:review` source), the **calendar** file (excluded from the
folder views; shown only in `:calendar`; wholesale
regenerated by sync), and the **meeting-tags** file (excluded from the
folder views; shown in `:meeting-tags`; durable and committed like any other).
They live directly in the org directory: `m.isNamedFile` matches only
there, so `projects/inbox.org` is never the inbox. The calendar and
meeting-tags files default to dotfile names (`.calendar.org`,
`.meeting-tags.org`).

### Windows

A window (`windows.go`) is a view (and pathView's scope), its rows,
cursor, scroll offset and jump list — the `window` struct. **`Model` embeds the active window's
`window`**, so `m.cursor`, `m.rows`, `m.view` always mean the active
window's and the rest of the package needs no notion of windows. The
others are parked in the leaves of a layout tree (`m.layout`, a
`layoutNode` per split or window; nil until the first `:split`, and
again once one window is left, so an unsplit screen renders exactly as
before). Switching windows swaps the embedded state with a leaf's.
Everything else — workspace, undo, folds (`collapsed`), marks,
registers, search — is shared. The window's fold level (`foldLevel`,
vim's `foldlevel`) is its own, but only `zm`/`zr`/`zM`/`zR` read or
apply it, writing it into the shared `collapsed` (`applyFoldLevel`), so
other windows on the same entries follow as for any other fold.

Two invariants follow. **Every `Update` ends with `syncWindows`**, which
swaps each inactive window in (`withWindow`), rebuilds its rows and puts
its cursor and its top row back on the same rows — that's how an edit made in one window
reaches the others. It skips a window when nothing has changed since its last
build: `buildRows` bumps the shared `Model.rowsGen` and stamps the window
with it (`builtGen`), its width and the minute (`Model.minute`: the agenda and
hide-closed depend on the time too), so a window still matching all
three is left alone and plain cursor motion rebuilds nothing. This leans on
the existing rule that every change to the files, folds or view is followed
by a rebuild: anything that changes rows without one would now go stale in
the other windows too. And **a window's pane geometry comes from
`activePane`/`listWidth`**, not `m.width`/`m.height` (the terminal):
`contentBudget` and body-line wrapping ask them. Panes are
laid out from the terminal size alone; each window's info buffer and
status line are drawn inside its own pane (`paneLines`), so its listing
gets what's left. `withWindow` and `View` record which pane a
swapped-in window is in as `m.fixedPane`, and run it in normal mode
(prompt and visual state belong to the active window). `View` renders each
pane on a copy of the model with that window swapped in and `m.width`
set to the pane's width, so row rendering needs no changes.

### Modes and input

`Model.mode` selects how a key is interpreted (normal, command, select,
deadline, search, confirm, visual, tag). Everything that
varies per mode is one `modeSpec` in `modes.go`'s `modeSpecs` table: its
key handler, how its prompt row is drawn, and any info-buffer sections it
adds — `Update`, `View` and the info buffer just look the spec up. Multi-key chords (`gg`, `dd`, `zo`, `m<letter>`,
counts like `3dd`) are driven by one `chord` field (the pending prefix
key) and a `pendingCount`; the keys themselves are `keymap` tables in
`keymap.go`, written `"g g"`, `"z o"`, `"d d"`. Colon commands
are the `commandTable` in `command_table.go` (names, optional argument,
handler); `runCommand` records history and calls `execCommand`, which
dispatches to a view (`viewSpecs`) or a table command. Tab completion
(`commandNames()`) is derived from both, so a command is defined in
exactly one place; a table command may also set `complete` to Tab-complete
its argument (`:edit`'s file names).

### Rendering

`View` draws `rows[offset:]` that fit, then the info buffer, status line
and command line — or, with splits, every window's rows, info buffer and status line
(`splitView`), then the command line. The info buffer (`infoBufferLines`) is a stack of
labeled sections whose content depends on mode, view and the current
headline. Colors/icons resolve through small `…Style`/`…Bg` methods with
built-in defaults overridden by `m.cfg.Colors`/`m.cfg.Icons`.
**`View` runs on every keypress, so nothing it calls may be expensive**:
anything that needs workspace-wide knowledge (the gutter's ▣ marker asks
it for every visible row) must go through a cached index like
`m.meetingIndex()`, never rescan the files.

### Known structural debt

These are recorded here so contributors don't mistake them for design:

1. **One `Model` struct, one package.** The files above split the code by
   topic, but they still all share a ~70-field `Model`, so nothing stops
   a file from touching state that isn't its own. Helpers that don't need
   `Model` have been moving out — date logic (`internal/orgdate`),
   subprocess logging (`internal/execlog`),
   editor and URL-formatter programs (`internal/extprog`), meeting linking
   (`internal/meetings`), and org link parsing and tree operations
   (`internal/org`) — but the remaining ~60 files still share the
   one `Model`.

## 6. Saving through git

The org directory is the root of a git repository and **git is the
store**: every `:w` is a commit on the main branch (`main_branch`), and
several orgtd instances — or orgtd and Emacs, or a `git pull` — are
reconciled by three-way merges. `internal/gitstore` does it all through
go-git; `internal/merge3` is the line merge.

**Managed paths.** Only the files the workspace `Filter` includes
(`Store.IsManaged`; see internal/workspace) take part.
Every other path is left as the main branch has it. A managed path git
ignores and doesn't track is written straight to disk instead of
committed (a gitignored `.calendar.org`); `.gitignore` files in
subfolders apply to the paths under them.

**Per-file bases.** Each `org.File` keeps `Base`, the bytes it was last
loaded, reloaded or saved as. A save sends each unsaved file as a
`gitstore.Edit{Base, Content}`, and the merge for that path is
`merge3.Merge(Base, Content, main's version)`. Basing each file on what
*it* was loaded from — not one repo-wide commit — is what lets a file
loaded from a dirty working tree, or reloaded with `:e!` mid-session,
merge without false conflicts, and lets `:w!` (`Edit.Force`) and
`:resolve` (`Base` := main's side of the conflict) reuse the plain save.
`gitState.seen` is only the commit polling compares against.

**`Store.Save`, in order** (`save.go`):
1. Commit the edits as a save commit S (on a commit of their bases), and
   point `refs/orgtd/<instance ID>` at it. From here a crash can't lose
   them.
2. Take the merge lock (`.git/orgtd/merge.lock`, a flock, plus a
   mutex: the flock only excludes other processes), read main (M).
3. Commit outside edits: managed files where the working tree differs
   from M (`commitOutsideLocked`, which also repairs stale index
   entries).
4. Merge each edit with M's version. Any conflict: stop, returning the
   marked-up files; the pending ref stays, nothing else changes.
5. Commit the merged tree with M as its **only** parent (linear history;
   the message carries an `Orgtd-Save: <S>` trailer). Merging the
   phone's branch (below) is the only two-parent commit orgtd makes.
6. Create `.git/index.lock` (git's own lock), write the changed files,
   write the new index into the lock file, move the branch with git's
   ref-lock protocol (`refs/heads/main.lock`, compare, rename), then
   rename the index into place. **Files are written before the branch
   moves**: a crash in between leaves them looking like outside edits
   with the merged content, which the next save commits, never like a
   revert of the merge. If the branch moved anyway, the files are put
   back and the merge retried.
7. Delete the pending ref, release the merge lock.

`failAt` lets tests "crash" between any two steps (`TestCrashAtEveryStep`).

**After a save** (`saveFiles`), a file whose merge result differs from
what was rendered is reparsed and swapped in (`swapFile`: loses undo and
marks, like `:e!`); then `reloadChanged` reloads every other loaded file
whose content on main differs from its `Base` — unless it has unsaved
edits (listed in `gitState.behind`, shown on the status line) — and
loads managed files new on main. `reloadChanged` does nothing unless
`safeToReload` (normal mode, no chord or count, not in insert mode),
since a reload invalidates headline pointers; `seen` only advances once
everything caught up, so polling retries.

**Polling** (`pollCmd`) recounts the other live instances
(`OtherInstances`, for the status line), brings in the phone's
branch (below), counts the commits a bare `git push` would send
(`PushStatus`, `push.go`: `pushDest` resolves the destination from git's
config the way `builtin/push.c` does — go-git's `ConfigScoped` doesn't
merge `push.*` — and the count is cached per main/tracking-ref pair),
and reads the branch every 2 s, all off the UI
goroutine: it touches only the `Store`, whose methods are safe to call
concurrently. `finishPoll` then, if the branch moved, calls
`reloadChanged` with its snapshot, unless `Store.Moves` changed since
the poll read it: a save made meanwhile is newer, and reloading the
poll's snapshot would roll its files back. The next poll is scheduled
only once a result arrives, so polls never overlap, and `Store.Close`
waits for one that's mid-merge. Uncommitted outside edits are
picked up at the next save, `:e!` or `:run` (`CommitOutsideEdits`).

**The phone's branch** (`Store.ApplyBranch`, `branch.go`). The iOS
app (ios/DESIGN.md) rebuilds `mobile` on every Sync as main plus its
queued changes, replaying each against the entry's fingerprint. When
one no longer applies (its entry changed on main), the phone never
drops it: it builds `mobile` on the commit its queue was made on
instead, for the desktop to merge. Each poll, under the merge lock
(`TryLock`: a busy lock just means next poll):
- if main is a proper ancestor of `mobile`, it moves main to `mobile`'s
  tip with `apply` — files, index, then the branch, exactly as a save's
  step 6 — so no new commit is made;
- otherwise, unless `mobile` is already in main, it three-way merges
  (`merge3`, per file) each managed file `mobile` changed since the
  merge base with main's, and commits the result with main and
  `mobile`'s tip as parents, then `apply`s it.
Either way the phone's tip lands on main as pushed: the phone
recognizes merged changes by commit ancestry (`gitsync.DropMerged`),
so a rebased or squashed copy would make it replay them, and a real
merge commit lets git find the right merge base when the phone later
pushes more on top of a merged tip. It does nothing when:
- the merge collides (`Conflict`, with each file's marked-up result and
  main's version). The UI keeps it (`gitState.mobileConflict`) and
  `:resolve` hands it to the merge tool, then `ResolveBranch` commits
  the resolution as the merge — merging it with main again, from the
  main it was resolved against, if main moved meanwhile, and refusing
  (`ErrBranchMoved`) if the phone pushed again, which the next poll
  merges afresh.
- `mobile` changes a path that isn't managed (`Unmanaged`): `apply` only
  writes managed files, so the rest would be left stale on disk.
- a file the move changes has an uncommitted outside edit that differs
  from the result (`Blocked`). Outside edits to other files stay on
  disk as outside edits.
Each reason becomes a status-line note saying what to do (`mobileNote`).
The outcome for a main/`mobile` pair that depends only on the commits
(`Conflict`, `Unmanaged`, already merged) is remembered
(`Store.notFF`), so polling doesn't walk the history every 2 s. A crash
partway leaves the result on disk as outside edits equal to it, which
the next poll accepts and finishes; if a save gets there first, it
commits them as outside edits instead, so the phone, not seeing its tip
on main, pushes the same changes again, which the next poll merges
(identical changes on both sides merge cleanly) — though its captures
would be appended again.
Only a local `mobile` branch counts: when the phone pushes to another
server, merging `origin/mobile` stays by hand.

**Instances and recovery.** An instance ID is `<host>-<pid>-<start
time>`; `Open` takes a flock on `.git/orgtd/instances/<ID>.lock` for the
process's life. `Orphans` lists pending refs whose instance lock is free
(dead), silently deleting any whose S is named by an `Orgtd-Save`
trailer on main; `:recover` loads `OrphanEdits` into memory and saves
them normally, dropping the refs once that succeeds.
`OtherInstances` counts the lock files it can't test-lock; unlike
`Orphans` it never removes a file (nor creates one): it runs every 2 s,
and removing a file in the gap between `Open` creating it and locking it
would leave that new instance with a lock nobody can see, so `Orphans`
would take its in-flight save for a crash. Since a test-lock can also
land in that gap, `Open` retries its `TryLock` briefly before failing.

## 7. Data conventions (properties and tags)

orgtd stores its own metadata as org properties, so it round-trips
through Emacs:

| Property | Set by | Meaning |
|---|---|---|
| `CREATED` | every new entry | Inactive timestamp of creation; orders items linked to a meeting |
| `LAST_REPEAT` | completing a repeating item | When it was last completed (instead of `CLOSED`) |
| `GCAL_EVENT_ID`, `GCAL_RECURRING_EVENT_ID`, `GCAL_CALENDAR_ID`, `GCAL_START`, `GCAL_END`, `GCAL_HTML_LINK`, `GCAL_SELF_RESPONSE_STATUS` | `:sync-calendar`, in the calendar file only | Identify and describe a synced event |
| `GCAL_EVENT_IDS` / `GCAL_RECURRING_EVENT_IDS` | `gM` | Attach an entry to one-off events / recurring series |
| `GCAL_EVENT_LINKS` / `GCAL_RECURRING_EVENT_LINKS` | `gM` | Title+URL snapshot taken at attach time, so the meeting still displays after it ages out of the sync window |
| `MEETING_TAG_EVENT_IDS` / `MEETING_TAG_RECURRING_EVENT_IDS` | `gt` on a calendar entry | In `meeting-tags.org`: which meetings a durable tag record applies to |

Tags matter semantically: an entry is **linked to a meeting** if it is
attached via `gM`, *or* shares a tag with the event (the event's own
tags, e.g. `@alice`, plus any `meeting-tags.org` tag for it). The
`recurring` tag is reserved and never counts as a match.

### Project↔meeting association

The product idea (CONCEPT.md): associate tasks and projects with Google
Calendar meetings so the agenda can surface them around the meeting. A
*recurring* series is identified by `GCAL_RECURRING_EVENT_ID` (stable
across occurrences); a *one-off* event by `GCAL_EVENT_ID`. Attaching to
the series ID, not an occurrence, is what lets something raised in last
week's standup show up before this week's. Hand-writing
`GCAL_EVENT_IDS`/`GCAL_RECURRING_EVENT_IDS` on any entry works the same
as `gM`.

## 8. Testing

- `internal/org`, `internal/config`, `internal/calendarsync`,
  `internal/gcal`, `internal/workspace`, `internal/agenda`,
  `internal/capture`, `internal/capturequeue`, `cmd/orgtd` have
  conventional unit tests. `internal/ui`'s
  `TestDesktopCaptureMatchesPhoneRendering` pins `gC`'s output to
  `internal/capture`'s.
- `internal/merge3` has table tests, randomized checks of the line diff,
  and a fuzz test of the merge identities.
- `internal/gitstore` tests build repositories in temp dirs with go-git
  and, when a `git` binary is installed, check `git fsck` and `git
  status` agree with what orgtd wrote: concurrent instances, conflicts,
  outside edits, ignored files, a held `index.lock`, and a crash at
  every step of a save followed by recovery.
- `internal/gitsync` and `mobilecore` tests run real git scenarios
  against a bare repository in a temp dir (`file://`, which go-git serves
  by running the `git` binary, so those tests need git installed).
- `internal/ui` tests construct a real `Model` over a workspace loaded
  from `testdata/orgdir` and drive it with simulated key presses
  (`sendKey`, `typeKeys`, helpers in `model_test.go`), asserting on
  `m.rows`, tree state, and rendered output. Tests that write to disk
  first copy the fixtures into a temp dir (`loadFixtureCopy`, which also
  makes it a git repository with `initRepo`, since saving needs one) —
  never write to the checked-in fixtures. `gitsave_test.go` runs two
  Models on one repository, as two orgtd processes.
- Round-tripping is covered by a golden corpus,
  `internal/org/testdata/roundtrip/*.org`, one file per group of
  constructs. `TestGoldenRoundTrip` (`roundtrip_test.go`) checks that
  each renders back byte for byte unedited (a CRLF file comes back LF,
  and a missing final newline is added), and that regenerating every
  entry, as for an edit, matches the checked-in `<name>.org.regen`
  (rewrite with `go test ./internal/org -run TestGoldenRoundTrip
  -update` and review the diff) and keeps every parsed field.
  `FuzzParseRender` checks the same two properties on any input, seeded
  from the corpus; run it with `go test ./internal/org -run '^$' -fuzz
  FuzzParseRender`.
- Documentation drift is tested too: `TestReadmeDocumentsEveryFlagAndConfigKey`
  (`cmd/orgtd`) fails when a flag or config key is missing from the
  README, and `TestDesignListsEveryUIFile` (`design_test.go`) when a
  non-test `internal/ui` file is missing from §5's file table, or the
  table names one that no longer exists.
- Run everything with `go build ./... && go vet ./... && go test ./...`.

## 9. Recipes for common changes

**Add a colon command.** (A command that just opens a view is a `viewSpec`
— see below.) Add an entry to `commandTable` (`command_table.go`): its
names, whether it takes an argument, and its handler. Completion and
dispatch need no other edits. Document it in README's command table and the
`:help`-visible text (README is embedded). Add a key-driven test.

**Add a normal-mode key or chord.** Add a `bind` line to `buildNormalKeys`
(`keymap.go`): the key (`"x"`, or `"g x"` for a chord — its prefix is
registered automatically) and the action. Use `bindKeepView` if the action
manages the viewport or mode itself. If it should work in visual mode,
bind it in `buildVisualKeys` too (shared cursor motions are in
`addMotions`). Document it in the README's keybinding tables.

**Add an undoable edit.** Implement `undoAction` in `undo.go` (mutate in
place; record old and new values), build it where the edit happens and
call `pushUndo`. Never set `m.dirty` directly.

**Add a mode** (a new prompt or sub-state). Add a `mode` constant (before
`numModes`), an `update` function, and an entry in `modeSpecs` (`modes.go`)
with its `prompt` and any `infoAbove`/`infoBelow`; enter it by setting
`m.mode`. `TestEveryModeHasAnUpdateHandler` fails if the spec is missing.

**Add a view.** Add a `viewKind` constant (before `numViews`) and an
entry in `viewSpecs` (`views.go`): its `command` (only pathView has
none), `label`, a `build`
function that appends rows to `dst`, and any of the optional fields
(`folds`, `empty`, `enter`, `open`, ...). Render any new row flavor by
adding a `rowKind` and a case in `renderRowWithBg`, and decide how
`sameRow` distinguishes duplicate rows. The `:command`, Tab completion,
status label, empty message and Enter behavior need no other edits;
`TestEveryViewHasACompleteSpec` fails if the spec is incomplete.

**Add a config setting.** Add the field (with its `toml` tag) to
`config.Config` — or one of its sections — and, if it has a built-in
default, to `config.Default` and `ApplyDefaults`. Layering
(`config.Overlay`) and `:config`'s sources pick it up by reflection. If
it names a program to run or a path on one machine, or holds a secret,
add its key to `machineLocalKeys` (`internal/config/layers.go`) so the
shared `.orgtd.toml` can't set it. If it needs a flag, add a field to
`flagValues`, register it in `defineFlags`, and add a `set(...)` line
in `resolveLayers` (`cmd/orgtd/settings.go`); a flag with a built-in
default also needs a case in `sameKey`, so an explicit zero flag is
reported as the default. Read it in `ui` as `m.cfg.<Field>`. Add a line to the `:config` listing
(`appendConfigRows`), `config.example.toml`, and the README.
`TestReadmeDocumentsEveryFlagAndConfigKey` fails if the README misses it.

**Run an external program.** Use `execlog.Run` so it appears in
`:log`; run it from a `tea.Cmd` unless it is guaranteed fast.

## 10. Original ideas that were not built

CONCEPT.md's vision still describes the direction, but these pieces do
not exist, so don't look for them in the code:

- **Guided inbox processing** (a `p` key walking an item into a
  project). `:review` is the implemented workflow instead: it toggles the `%` register, which pins the
  inbox's next item while you navigate and re-file it by hand.
- **Meeting capture from Google Docs action items.** Only Calendar is
  integrated; there is no Docs/Drive/Meet client. Capture-time meeting
  attachment is `gX`/`gM`, and `o`/`O` in `:calendar`.
- **Browsing completions by week or month.** `:snippets` covers one
  rolling window, `snippets_window_days`, grouped by day.
- **Background calendar polling and `R`/`:refresh`.** Sync is manual
  (`:sync-calendar`).
- **`.orgtd/` tool-managed directory, `agenda.org` output, `:ID:` and
  `CAPTURED_AT` properties, `projects.org` as a special file.** Agenda
  is computed in memory only; the only special files are inbox, calendar
  and meeting-tags (by configurable base name).
- **File watching** and **flush-on-every-mutation.** Other writers'
  changes arrive through the main branch instead (§6).
- **An entry-level merge** (matching entries by `:ID:` or outline path,
  merging their fields separately). Merges are line-based, so two
  instances appending under the same parent conflict.

## 11. Open questions

- Archiving finished items; `DONE` entries currently just hide.
- Commit messages describe entry-level changes found by comparing each
  file with its Base (`org.CommitMessage`), not the edits that produced
  them, so they also cover outside edits. A refile between files shows
  as a remove in one and an add in the other.
- Unsaved edits are lost in a crash; autosaving them to the pending ref
  would close that gap.
