# orgtd for iOS — Design & Implementation Plan

Status: **built** (phases 1–9). Phase 0's on-device checks, R1 (App
Groups under free signing) and a real clone and push from a phone, are
still unverified: everything was tested in Go and in the simulator only.
This document records the design decisions and the order the work was
built in. §10 lists where the build departs from the plan. Build and
setup instructions are in [README.md](README.md). The
desktop app's own design is in [../DESIGN.md](../DESIGN.md); its
behavior is specified by [../README.md](../README.md).

## 1. Summary

An iPhone app, touch-native (no vim keys), that does two things:

1. **Captures** new items into the inbox — from inside the app or from
   the iOS share sheet.
2. **Reads** the org directory — an agenda, the inbox, and a read-only
   outline browser.

The phone's writes are **appending new top-level entries to
`inbox.org`** and **changing an entry's TODO keyword** (added later; see
§10), committed to a dedicated `mobile` git branch that the user merges
into `main` by hand on the Mac. The phone never merges and never
resolves a conflict. (As built, the phone also edits, adds, moves and
deletes entries, and desktop orgtd fast-forwards or merges `mobile`
into `main` itself, with the user resolving any conflict there; see
§10.)

## 2. Decisions

| Topic | Decision |
|---|---|
| Devices / UX | iPhone only, touch-native (lists, sheets, swipe). No hardware-keyboard/vim mode |
| File access | The org directory is a git repo; the app keeps its own clone |
| Git host / auth | Any git server reachable over SSH (originally GitHub; changed so the org files needn't be hosted by a third party — a self-hosted server, typically reached over Tailscale). An ed25519 key generated on the device and stored in the Keychain; the user adds it to the server account's `authorized_keys`, restricted to `git-shell`. The server's host key is shown at setup for the user to verify by fingerprint, then pinned |
| Phone writes | Appends to `inbox_file` (default `inbox.org`), and TODO-keyword changes to existing entries (§10). No other edits, deletes, or IDs added to existing entries |
| Branch | All phone changes live on `mobile`. The user merges `mobile` → `main` on the Mac with a normal merge or fast-forward (never squash/cherry-pick) — as built, desktop orgtd fast-forwards or merges it automatically (§10) |
| Commit / push | Each capture is committed automatically; pushing only happens on an explicit **Sync** |
| Branch upkeep | On Sync, `mobile` is rebuilt as `origin/main` + the still-unmerged captures and force-pushed (with lease) |
| Fetch | On launch, on returning to foreground, and on Sync. Fetch is read-only and can't conflict |
| Capture fields | Keyword (optional; one of the configured not-done keywords), title, body, tags (autocompleted), SCHEDULED / DEADLINE. `CREATED` is stamped automatically |
| Capture entry points | In-app and share-sheet extension. No widget, Siri, or Shortcuts for now |
| Read views | Agenda (Overdue / Due Today / Upcoming / Next Actions), Inbox, read-only Outline browser with search |
| Not in scope (yet) | Editing existing entries beyond their keyword, meetings/calendar, `:review`, Google integration, iPad |
| Config | A `.orgtd.toml` committed to the org repo, read by both desktop and phone |
| Stack | SwiftUI app + share extension; Go core compiled with `gomobile bind` |
| Code location | This repo, under `ios/` (Xcode project) plus a Go package `mobilecore/` |
| Distribution | Free Xcode personal-team provisioning (7-day re-signing) |

## 3. Architecture

```
┌──────────────────────────── iOS app (SwiftUI) ───────────────────────────┐
│  AgendaView   InboxView   OutlineView/SearchView   CaptureSheet   Settings│
│        │            │              │                    │           │     │
│        └────────────┴──────┬───────┴────────────────────┘           │     │
│                      CoreClient (Swift wrapper, JSON decode)   KeychainKey│
└────────────────────────────┼──────────────────────────────────────────┬──┘
                             │ gomobile bind (Mobilecore.xcframework)   │
┌────────────────────────────▼──────────────────────────────────────────▼──┐
│ mobilecore (Go)                                                           │
│   Sync / Agenda / Inbox / Outline / Search / Tags / Capture / Status      │
│   ├── internal/gitsync   (go-git: clone, fetch, rebuild mobile, push)     │
│   ├── internal/capturequeue (pending-capture JSON queue)                  │
│   ├── internal/agenda    (extracted from internal/ui — shared w/ desktop) │
│   ├── internal/workspace, internal/org, internal/orgdate, internal/config │
└───────────────────────────────────────────────────────────────────────────┘
        ▲
        │ appends to queue only (no git, no Go runtime required)
┌───────┴────────────────┐
│ Share extension (Swift)│
└────────────────────────┘
```

### 3.1 Why a Go core

- **Behavioral parity.** Agenda bucketing, repeater math and missed
  counts, SOMEDAY/`agenda = "skip"` handling, configurable keywords, and
  capture rendering already exist in Go. Porting them to Swift means two
  implementations that drift.
- **Git.** go-git is pure Go and supports SSH (via `x/crypto/ssh`) and
  `ForceWithLease` pushes. In Swift, the only real option is building libgit2
  for iOS yourself, and the Swift wrappers for it are mostly unmaintained.
- **Cost.** gomobile only bridges simple types, so `mobilecore` exposes a
  small, coarse API whose results are JSON strings. Swift decodes them
  into `Codable` structs.

### 3.2 Storage on device

All under the App Group container (shared by app + share extension; see
§7, risk R1):

```
<group>/repo/            go-git working clone (checked out at local `mobile`)
<group>/captures.json    pending-capture queue (source of truth, §4.1)
<group>/sync-state.json  pushed-tip history, last fetch/sync times, last error
```

The SSH private key lives in the Keychain (shared access group), not on
disk. Swift reads it and passes it to `mobilecore.Sync` per call.

## 4. Git flow

### 4.1 The capture queue is the source of truth

`captures.json` holds every capture not yet known to be on `origin/main`:

```json
{
  "id": "6F1C…",               // UUID; queue-internal, never written to org files
  "createdAt": "2026-11-14T09:12:00-08:00",
  "keyword": "TODO",             // optional
  "title": "Call the plumber",
  "body": "re: kitchen sink",
  "tags": ["home"],
  "scheduled": null,
  "deadline": "2026-11-18"
}
```

The git branch is *derived* from the queue every Sync, so the phone
never has to reason about its own commit history.

### 4.2 Capture (no network)

1. Append the capture to `captures.json` (share extension does only this).
2. In the app: `mobilecore.Capture` also appends the rendered entry to
   `inbox_file` in the working tree and commits it on local `mobile`, so
   the read views show it immediately. ("Auto-commit, manual push.")

### 4.3 Sync

```
1. fetch origin (main, mobile)
2. for each pushed tip T recorded in sync-state.json:
       if T is an ancestor of origin/main:
           remove T's capture IDs from the queue; drop T from the history
3. reset local mobile to origin/main (hard; working tree too)
4. for each pending capture, oldest first:
       append rendered entry to inbox_file; commit
           message: "Capture: <title>"   author: settings name/email
5. if local mobile == origin/main: delete remote mobile if it exists (nothing pending)
   else: push local mobile → origin/mobile, force, with lease = last-seen origin/mobile
6. record new tip → [capture IDs it contains] in sync-state.json
```

Properties:

- `origin/mobile` always differs from `origin/main` only by lines
  appended to the end of `inbox_file` — as planned. As built, it also
  holds the queued state changes, edits, additions, moves and deletes,
  each replayed onto the new `origin/main` after the captures. If one
  no longer applies (its entry changed), `mobile` is built instead on
  the commit the queue was made on, for the desktop to merge (§10);
  nothing is dropped. Otherwise `origin/mobile` is `origin/main` plus
  commits that apply cleanly, so merging it is a fast-forward unless
  `main` moved after the phone's last Sync.
- If the user merged an *older* pushed tip (fetched before a later
  Sync), step 2 still recognizes exactly the captures that tip held.
- A lease failure (someone else moved `origin/mobile`) aborts the push and
  surfaces an error. The phone never overwrites a branch it didn't write
  last.
- Fetch-only refresh (launch/foreground) runs steps 1–4 locally but
  skips 5–6, so the read views always reflect current `main` + pending
  captures without pushing.

### 4.4 Rendering an appended entry

The rendering must match what desktop `gC` produces (see
`internal/ui/capture.go`, `insertHeadlineAt`):

```org
* Call the plumber                                                :home:
  DEADLINE: <2026-11-18 Wed>
  :PROPERTIES:
  :CREATED:  [2026-11-14 Fri 09:12]
  :END:
  re: kitchen sink
```

- Render the one headline with `internal/org` and append its bytes to the
  file's **raw** contents, after making sure the file ends in a newline. Do
  not re-render the whole file, so the diff is purely an append.
- `CREATED` uses the capture's `createdAt` (the moment you captured it,
  not the moment of Sync).
- Dates: the capture sheet offers a date picker *and* a text field
  parsed by `orgdate` (so `3d`, `2w`, `next tue` mean exactly what `gd`
  accepts on the desktop).

### 4.5 On the Mac

- Merge `mobile` into `main` normally (gitui / jjui / git). Concurrent
  appends to the inbox on both sides are an ordinary merge conflict,
  resolved by keeping both. As built, a running desktop orgtd does this
  itself, fast-forwarding or merging, and asks the user to `:resolve`
  a conflict (§10). (The original plan recommended
  `merge=union` for the inbox; that was dropped once the phone could
  edit existing lines, which a union merge would duplicate.)

## 5. Read views

All computed in Go from the working tree (`origin/main` + pending
captures), returned as JSON.

| View | Content | Interaction |
|---|---|---|
| **Agenda** | Overdue, Due Today, Upcoming (`agenda_window_days`), Next Actions, the same rules as desktop `:agenda` minus Meetings | Tap → the entry in the Outline, details open (in place for one the Outline leaves out); pull-to-refresh = fetch |
| **Inbox** | Top-level non-done headlines of `inbox_file`, in file order; pending (unpushed or unmerged) captures badged | Tap → details in place. A pending capture can be **deleted or edited before it's merged**, since it's still only in the queue |
| **Outline** | Every loaded file except `calendar_file`/`meeting_tags_file`, honoring `outline_ignore_files` and `hide_closed_after` (with a toggle), plus the `reference/` files, as one tree whose top layer is the files | Chevrons expand/collapse files and children; tap → details in place |
| **Search** | Case-insensitive substring over title, tags, body, as desktop `/` | Results list → tap reveals the entry in the outline, details open (as the Agenda does) |
| **Entry details** | Opened in place within the list (one at a time), so the entry is seen in context: full title, dates, body with tappable org links, tags, properties, state menu and pencil | The pencil swaps the details for the edit form, also in place (see §10) |
| **Status bar / Settings** | Last fetch, last successful push, number of pending captures, last error; SSH public key (copy button), repo URL, author name/email | |

Editing or deleting a capture that is still pending is allowed (it isn't
an existing entry on `main` yet). The next Sync rebuilds `mobile` from
the queue, so this needs nothing special in git.

## 6. `mobilecore` API (gomobile)

All calls are synchronous; Swift runs them off the main actor. Errors are
returned as Go `error` (bridged to Swift `throws`).

```go
package mobilecore

// Setup / status
func GenerateSSHKey() (pubKeyOpenSSH string, privKeyPEM []byte, err error)
func Clone(groupDir, repoURL string, privKey []byte) error
func Status(groupDir string) (json string, err error)

// Git
func Refresh(groupDir string, privKey []byte) error             // §4.3 steps 1–4
func Sync(groupDir string, privKey []byte, authorName, authorEmail string) error // §4.3 all steps

// Capture
func Capture(groupDir, captureJSON, authorName, authorEmail string) error
func UpdatePendingCapture(groupDir, captureJSON string) error
func DeletePendingCapture(groupDir, id string) error
func ParseDate(input string, nowUnix int64) (isoDate string, err error)
func Tags(groupDir string) (json string, err error)

// Read views
func Agenda(groupDir string, nowUnix int64) (json string, err error)
func Inbox(groupDir string) (json string, err error)
func Outline(groupDir string, showClosed bool, nowUnix int64) (json string, err error)
func Search(groupDir, query string) (json string, err error)
func EntryText(groupDir, entryID string) (orgText string, err error) // for sharing
```

Time always comes in from the caller (`nowUnix`), mirroring the desktop's
`m.now()` rule, so tests can pin the clock.

The share extension does **not** link `Mobilecore.xcframework`. It
appends to `captures.json` with a small Swift `Codable` writer (file
coordination via `NSFileCoordinator`), which keeps it within extension
memory limits. The app picks up new entries on next foreground (then
`Capture`-commits them locally).

## 7. Risks / open questions

- **R1: App Groups on free provisioning.** The share extension needs an
  App Group (shared container + Keychain access group). I haven't
  confirmed whether free personal-team signing allows App Groups.
  **Check this first (phase 0).** Fallbacks, in order: (a) expose capture as
  an App Intent, which appears in the share sheet through Shortcuts and runs
  inside the app, so no group is needed; (b) a paid developer account.
- **R2: gomobile + go-git binary size / build friction.** go-git pulls a
  sizeable dependency tree. Acceptable for a personal app, but verify
  the xcframework builds for `ios` and `iossimulator` with the Go version
  in `go.mod`.
- **R3: Clone size.** go-git clones fully into memory-backed packfile
  handling. If the org repo history is large, use a shallow clone
  (`Depth: 1`) for `main`. The merge-detection ancestor check (§4.3 step
  2) then needs enough depth to reach pushed tips. Deepen on demand, or
  fall back to matching `CREATED` + title in `origin/main:inbox_file`.
- **R4: 7-day re-signing** under free provisioning. Data survives
  reinstall-over-top. Document "re-run from Xcode weekly". The app reads
  `ExpirationDate` from its bundled `embedded.mobileprovision` and shows
  a banner from 24 hours before it (and the date in Settings). It also
  schedules a local notification for that moment, replaced on every
  launch and return to the foreground, so it fires even when the app
  isn't running.

## 8. Implementation plan

Each phase ends in something testable. Phases 1–2 are desktop-side
changes that ship on their own and must keep `go test ./...` green and
README/DESIGN.md current (per repo convention).

### Phase 0 — Feasibility spike (½ day)

- Minimal Xcode project in `ios/` with an app + share extension, signed
  with the free personal team, sharing an App Group file and a Keychain
  item. **Answers R1.**
- `gomobile bind` of a hello-world package that imports go-git and does
  an SSH `ls-remote` against the real repo. **Answers R2.**
- Exit: both work on a physical iPhone, or switch to the R1 fallback.

### Phase 1 — Extract `internal/agenda` (desktop refactor)

- Move `agendaEntries`, `agendaSection`, `nextActionHeadlines`,
  `keywordAgenda` (and the `agendaEntry` type) from `internal/ui/agenda.go`
  into a pure package `internal/agenda` taking a `*workspace.Workspace`,
  the resolved `config.Config`, and `today`. `ui` keeps only row building
  (`appendAgendaRows` etc.) on top of it.
- Likewise extract the outline visibility predicates the phone needs
  (stale-`CLOSED` hiding, `outline_ignore_files`, special-file exclusion)
  if they currently live in `ui`.
- Move the pure parts of agenda tests to `internal/agenda`.
- Update DESIGN.md §3 package map and dependency graph.
- Exit: no behavior change; all tests pass.

### Phase 2 — `.orgtd.toml` in the org directory (desktop feature)

- `config.Load` gains a repo-level layer: `<org_dir>/.orgtd.toml`. New
  precedence: flag > `$ORGTD_DIR` (dir only) > `~/.config/orgtd/config.toml`
  > `<org_dir>/.orgtd.toml` > built-in default. The repo file can't set
  `org_dir` itself (circular), or machine-local keys (`editor`,
  `[[commands]]`, `url_formatter`, `format_links_url_formatter`, `scratch_dir`, `debug`, `[gcalsync]` secrets). Reject or
  ignore those with a warning.
- Note: `org_dir` must be resolved before the repo file is read, which
  changes `resolveConfig`'s order.
- `:config` shows which layer each value came from.
- README "Config file" section updated; tests for precedence.
- Exit: desktop reads keywords/inbox_file/agenda days from the repo
  file; phone can reuse the same loader.

### Phase 3 — Capture rendering & queue (Go, no git)

- `internal/capturequeue`: load/save `captures.json` with atomic writes;
  add/update/delete by ID; tolerant of entries appended by the share
  extension.
- A shared capture renderer used by both desktop `gC`'s template and the
  phone, so `CREATED` format, property drawer and planning line are
  identical. At minimum, a golden test asserting phone output == desktop
  output for the same input.
- `AppendEntry(path, rendered)`: raw-byte append with newline fixup.
- Exit: unit tests incl. round-trip (append → `org.ParseFile` → same
  fields).

### Phase 4 — `internal/gitsync` (Go)

- go-git wrapper: `Clone`, `Fetch`, `RebuildMobile(queue)`, `Push` with
  `ForceWithLease`, ancestor check, pushed-tip history in
  `sync-state.json`. SSH auth from an in-memory key (`ssh.NewPublicKeys`),
  the server's host key pinned (confirmed by fingerprint at setup; see §10).
- Tests against a local bare repo (file:// remote) in a temp dir:
  - capture → sync → `origin/mobile` = main + appended lines only
  - main advances → sync rebuilds on new main, still append-only
  - user merges older tip → only that tip's captures leave the queue
  - user merges latest tip → queue empty, remote `mobile` deleted
  - someone else moves `origin/mobile` → lease failure, nothing pushed
- Exit: all scenarios green with `go test`.

### Phase 5 — `mobilecore` package + xcframework

- Thin facade over phases 1–4 implementing §6, JSON DTOs with stable
  field names (documented in Go doc comments, mirrored as Swift
  `Codable` structs).
- `scripts/build-mobilecore.sh`: `gomobile bind -target=ios,iossimulator
  -o ios/Frameworks/Mobilecore.xcframework ./mobilecore`. Add the
  xcframework to `.gitignore`.
- Exit: Go tests for each API call against `testdata/orgdir`; framework
  builds.

### Phase 6 — iOS app: setup & read views

- Onboarding: generate key → show the restricted `authorized_keys` line
  with a copy button → enter repo SSH URL and author name/email → check
  server (shows its host key fingerprint to verify) → trust and clone.
- `CoreClient` actor wrapping `Mobilecore` calls off the main thread.
- Tab bar: **Inbox** (with a large **Capture** button), **Outline**
  (with search), **Agenda**; a toolbar **Sync** button, whose icon
  shows sync status (running, unreachable, failed). There is no status
  line; Settings has the details.
- Refresh on launch / `scenePhase == .active`; pull-to-refresh on each
  list.
- Keyword colors from config (hex values map directly; ANSI codes
  mapped via a 256-color table).
- Exit: on device, the three views match desktop `:agenda`/outline for
  the same commit.

### Phase 7 — Capture UI & sync

- Capture sheet: title (required), body, tags token field with
  suggestions from `Tags()` (most-used first) on the field's own
  line, SCHEDULED/DEADLINE each with a date picker
  and a free-text field run through `ParseDate`.
- Pending captures badged in Inbox; swipe to edit/delete while pending.
- Sync button → `Sync`; failures shown on the Sync button's icon, with
  details in Settings (lease failure, auth failure, network).
- Exit: capture on phone → Sync → merge `mobile` on Mac → desktop orgtd
  shows it in the inbox → phone's next Sync clears its pending badge.

### Phase 8 — Share extension

- Share text or URL → capture sheet prefilled (URL into body; page title
  into title when provided by the host app) → write to `captures.json`
  only.
- App imports new queue entries into the working tree on foreground.
- Exit: share from Safari → item visible as pending in app.

### Phase 9 — Docs

- `ios/README.md`: build prerequisites (Xcode, gomobile), phase-0 signing
  notes, weekly re-sign, server and key setup, recommended `.gitattributes`.
- Root README: mention the iOS companion, `.orgtd.toml`, and the
  `mobile` branch workflow.
- Root DESIGN.md: link here; add `mobilecore`, `internal/agenda`,
  `internal/gitsync`, `internal/capturequeue` to the package map.

## 9. Possible later work (explicitly deferred)

- State changes / edits on the phone (would need stable `:ID:`s and
  operation replay; see design discussion).
- Meetings section (from `calendar.org` as last pushed by the Mac).
- Widgets, Control Center / Action button, Siri / Shortcuts capture.
- iPad layout and hardware-keyboard (vim-style) navigation.
- Desktop orgtd auto-merging `mobile` during `:run`. (Built differently:
  orgtd fast-forwards or merges it while polling; see §10.)

## 10. As built: departures from the plan

- **Share extension → app handoff.** The extension doesn't append to
  `captures.json`. It writes one file per capture to
  `<group>/incoming/<id>.json`, and `Refresh`/`Sync` fold those into
  the queue (`capturequeue.Import`). The app's Go code can't take part
  in `NSFileCoordinator`, so this way the two processes never write the
  same file.
- **Keychain.** Only the app reads the SSH key, so the Keychain item is
  app-private, with no shared access group.
- **API (§6).** gomobile can't return three values, so
  `GenerateSSHKey` returns a `KeyPair` object. `Refresh`, `Capture`,
  `UpdatePendingCapture` and `DeletePendingCapture` also take the author:
  each one rebuilds `mobile`, which commits. `Capture` returns the new
  ID. The plan's list gained a few calls: `SetTimeZone` (Go can't find
  the device's zone on iOS; `time/tzdata` is embedded), `PublicKeyFor`,
  `PendingCapture` (for the edit sheet) and `RemoveClone`.
- **Deterministic rebuilds.** Each capture commit uses the capture's
  `createdAt` as its author and committer time. Rebuilding the same
  queue on the same base therefore gives the same hashes, so a refresh
  followed by a sync pushes nothing new.
- **Lease.** Before pushing, the phone requires `origin/mobile` to be
  absent or equal to what it last pushed (`lastPushed` in
  `sync-state.json`). The push itself also carries go-git's
  `ForceWithLease`, which catches a move between fetch and push. go-git
  can't lease against a ref that doesn't exist, so the very first push
  relies on the pre-check alone.
- **Pending captures.** The working-tree inbox is the base branch's
  inbox plus one appended headline per queued capture, in order, but
  later additions can land among them, so they're found by content: the
  top-level headline with the capture's CREATED stamp and title,
  matched from the end of the file. No marker is written to the file. Every view marks them (`entry.Pending`,
  `CaptureID`), so they can be edited as captures or deleted anywhere.
- **Base branch.** It's the remote's default branch at clone time
  (recorded in `sync-state.json`), not a hard-coded `main`. The org
  directory must be the repository root.
- **Shallow clones (R3).** Not implemented. Clones are full.
- **Colors.** The built-in keyword, tag and timestamp colors moved into
  `internal/config` (`Config.KeywordColor`), so both front ends resolve
  them the same way.
- **Any SSH server, not just GitHub.** The URL may be scp-like
  (`user@host:path`) or `ssh://user@host:port/path`, and its user is the
  SSH login (default `git`). There are no built-in host keys: at setup,
  `ScanHostKey` connects without authenticating, preferring an ed25519
  host key, and shows its SHA-256 fingerprint. Once the user confirms it,
  `Clone` records it in `sync-state.json` (`hostKey`). Every later
  connection asks for that key type only and refuses any other key
  (`gitsync.ErrHostKeyMismatch`). A changed server key means removing
  the clone and setting up again.
- **Phone storage.** Everything lives under `<group>/data/`, which is
  excluded from backups and has `NSFileProtectionComplete`. The flags are
  set on the directory, not on individual files: files there are replaced
  by temp-file-and-rename, which would drop a per-file backup exclusion,
  and new files inherit the directory's protection class. The trade-off
  is that captures not yet synced aren't in any backup.
- **Keyword at capture.** A capture may carry a keyword. `mobilecore`
  rejects any keyword that isn't one of the repo config's not-done
  keywords. The share extension can't read the config, so the app
  writes the list to `keywords-cache.json` for it after each refresh.
  A keyword the extension sends from a stale cache isn't re-checked on
  import; if it's no longer configured, the desktop reads it as part of
  the title.
- **Unreachable server.** The phone is often out of reach of its server
  (one on the home network, for instance), so every network operation
  is bounded:
  - The TCP connect and SSH handshake give up after `ConnectTimeout`
    (8 s), once the server has spoken, after `IdleTimeout` (45 s) of
    silence, and overall after `OperationTimeout` (2 min; a clone,
    10 min).
  - go-git doesn't bound the handshake and takes no dialer, so SSH
    connections go through a registered `x/net/proxy` scheme
    (`orgtd-direct`) that dials directly and sets the deadlines.
  - Failures to connect at all are reported as `ErrUnreachable`.
  - On the Swift side, returning to the foreground always runs
    `RefreshLocal` (import share captures and rebuild, no network). It
    fetches only when the back-off allows: at most once a minute, and
    after an unreachable server 1, 5, 15, then 30 minutes.
    Pull-to-refresh and Sync always try.
  - Nothing retries on its own or runs in the background.
- **State changes** (added after the original design, which deferred
  them). The phone can set an entry's TODO keyword, with the same
  effects as desktop `r`: CLOSED, or a repeater's advance and
  LAST_REPEAT. Both front ends now compute this with
  `orgdate.ChangeState`.
  - **Queue.** A change is queued in `state-ops.json`
    (`capturequeue.StateOp`): file, title path, a fingerprint of the
    entry's own text, from/to keyword, and the time, which is also its
    CLOSED stamp, so replays are identical. Captures and changes share
    the pushed-tip bookkeeping and leave their queues the same way.
  - **Replay.** On every rebuild, captures are committed first, so a
    change to a still-pending capture finds it. Then each change is
    replayed as its own commit.
  - **Minimal diff.** `org.Parse` now records each entry's own line
    range (`SrcStart`/`SrcEnd`), and only the lines that change are
    rewritten: the headline line, the planning line if it changed, and
    LAST_REPEAT. The diff is one or two lines, and the rest of the file
    is untouched byte for byte.
  - **Stale changes.** A change whose entry no longer matches (renamed,
    moved, edited or already changed on the desktop) isn't guessed at:
    it waits for the desktop to merge it (see "Nothing is dropped",
    below). An earlier version dropped it and reported it once
    (`State.Dropped`, `DismissDropped`, still shown for those).
  - **merge=union guard.** Not recommended anywhere, but a repository
    might already set it: changes are refused in any file
    `.gitattributes` gives `merge=union`, which would duplicate the
    edited line (`gitsync.UnionMerged`).
- **Editing entries.** The same queued change can also carry an
  `EntryEdit`: title, tags, body, SCHEDULED and DEADLINE, each set only
  if the user changed it.
  - `mobilecore.EditEntry` compares the form against the values it was
    filled with (`entry.ScheduledInput`/`DeadlineInput`, dates without
    cookies; the dedented body), so untouched fields aren't rewritten.
  - On replay, `patchEntry` rewrites only what changed: the headline
    line, the planning line, and the body. The body is re-indented to
    its old common indentation, and the property drawer and the entry's
    trailing blank lines are kept.
  - A changed date keeps the old timestamp's repeater and warning
    cookies (`reschedule`).
  - Commit message: "Edit: <new title>". The pending marker follows a
    renamed entry.
- **Adding entries in the outline.** At first every list started and
  ended with a "New entry" row, which took too much room; then an
  entry's long-press menu had Insert above / below / child
  (`mobilecore.AddEntryBeside`, still in the core but unused). Now the
  start and end rows are back, but only while arranging (below), and
  each opens the capture fields in place where the entry will go
  (`AddEntry`, first or last under a parent or at the top level). A
  file with no entries showing always has a "New entry" row.
  - **Queue.** An addition is another queued change: a `StateOp` with
    `Insert` set (`capturequeue.EntryInsert`: first or last, and the
    entry as a `capture.Capture`). Its title path and fingerprint are
    the parent's, empty for a top-level entry, or with `Beside` the
    sibling's it goes right before or after. It shares the replay,
    pushed-tip bookkeeping and dropping of the other changes.
  - **Rendering.** The entry is rendered as a capture is, with CREATED
    (as desktop `o`/`O` stamp it), at the parent's level plus one
    (`capture.RenderAt`).
  - **Minimal diff.** On replay, `applyInsert` splices the entry's lines
    in and touches nothing else. First goes right after the parent's own
    lines, or before the file's first headline. Last goes after the
    parent's last descendant, or at the end of the file. Beside a
    sibling, it goes right before the sibling's headline, or right
    after its last descendant. When the line
    before the new entry is blank, the entry gets a trailing blank line
    too, so blank-line spacing stays even.
  - **Stale parents.** If the parent (or sibling) no longer matches
    (renamed, edited or removed on the desktop), the addition waits for
    the desktop to merge it like any other change.
  - **IDs.** Entry IDs are index paths, so an added entry renumbers
    its later siblings. `AddEntry` and `AddEntryBeside` return the new
    entry's ID, and the Outline renumbers the expanded rows it holds in
    the same update that shows the new outline (`Renumbering`).
  - **After adding.** A pending added entry can be edited or have its
    state changed like any other entry: those are later ops that find it
    after it's replayed, and deleted the same way.
  - The merge=union guard doesn't apply: an addition only adds lines.
    Reference files take additions, without a keyword.
- **Indenting and outdenting.** While arranging, swiping an Outline row
  right or left moves the entry one level, as desktop `>>`/`<<` do
  (`mobilecore.ShiftEntry`): a demote makes it the last child of its
  previous sibling, a promote the next sibling of its parent.
  - **Queue.** Another queued change: a `StateOp` with `Move` set
    (`capturequeue.EntryMove`: the delta, and the entry's title path
    once moved, which marks it pending).
  - **Minimal diff.** `applyMove` changes only the stars of the
    subtree's headline lines. A demoted entry already follows its new
    parent in the file, so nothing moves. A promoted entry's subtree is
    cut and put back after its parent's subtree, past any later
    siblings, which stay children of the parent. Planning, drawer and
    body indentation is left as written: org reads it either way, and
    rewriting it would touch every line of the subtree.
  - **Stale moves.** A move waits for the desktop like other changes if
    the entry changed, and a demote also if the previous sibling isn't
    the one it was made against, so it never lands under a different
    entry.
  - **IDs.** `ShiftEntry` returns the entry's new ID, and the Outline
    carries its expanded and open rows over to their new IDs
    (`Renumbering`, which also handles additions), expanding the new
    parent so the entry stays in sight.
  - Indenting under a closed entry the Outline is hiding makes the
    entry disappear with it until closed entries are shown.
- **No Inbox tab.** Once the Outline could add entries, its last
  inserts into the inbox file did everything the Inbox tab's
  Capture button did, so the tab, the capture sheet and
  `mobilecore.Inbox` were removed. The tabs are Outline and Agenda. A
  pending capture's Delete moved from the Inbox's swipe action to the
  long-press menu of any of its rows (now the general Delete, below).
  The share extension still captures as before.
- **Agenda first.** The Agenda tab comes first and is the one the app
  opens on, matching desktop orgtd's default `default_view`. It's
  hard-coded: the phone doesn't read `default_view`.
- **Capture button.** A round **+** in the lower right of both tabs
  (`CaptureButton`) brings a capture sheet back, so capturing doesn't
  mean scrolling the Outline to the inbox file's end. The sheet is the
  share extension's `CaptureForm`, and saving is an Outline insert at
  `.end` of `inbox_file` (`addEntry`), not a share-sheet capture:
  appending at the end renumbers nothing, so no view has IDs to carry
  over. The button sits above the tab bar in a bottom safe-area inset
  of each tab's root, so lists scroll their last rows past it, and it
  hides while the keyboard is up so it never covers a form. (Beside
  the iOS 26 floating tab bar was tried and looked out of place.)
- **Deleting entries.** An entry's edit form has a trash button beside
  Cancel (it was in the long-press menu until that became arranging,
  then briefly in the details and a swipe, but deleting is rare enough
  to be a step away), after a confirmation that counts what's under it (`entry.Descendants`, which
  includes hidden closed entries). It deletes the entry with its
  subtree, as desktop `dd` does (`mobilecore.DeleteEntry`). A pending
  capture is taken out of the queue instead (`DeletePendingCapture`).
  - **Queue.** Another queued change: a `StateOp` with `Delete` set.
    Besides the entry's own fingerprint, it records one of the whole
    subtree (`gitsync.SubtreeFingerprint`). A child changed on the
    desktop since then leaves the delete for the desktop to merge, so
    the phone never deletes an edit it hasn't seen.
  - **Minimal diff.** The replay removes exactly the subtree's lines.
  - The merge=union guard applies: a union merge would bring the deleted
    lines back.
  - The Outline drops the deleted subtree's rows from its expanded set
    and renumbers the rest (`Renumbering` with no insert). The Agenda
    just closes its open row.
- **Arranging.** Long-pressing an Outline entry enters an arranging
  mode, until Done in the toolbar (which replaces the other buttons).
  Arranging, taps don't open details; rows drag up and down (the
  List's own `onMove`, enabled only then, so its long-press-to-drag
  never competes with the long press that enters the mode); swipes
  indent and outdent; and every visible list starts and ends with a
  "New entry" row. The long-press menu is gone, from the Agenda too:
  Edit, state and Delete are all in an entry's open details.
  - **Reordering only among siblings.** A drag moves an entry before
    the first sibling at or after the drop, or after the last one; a
    drop outside its parent's list snaps back. Moving between parents
    is an indent or outdent, so a drop is never ambiguous about depth.
    The exception is files (below).
  - **Queue.** Another `EntryMove`, with Delta 0 and an `Anchor`: the
    sibling's title and fingerprint, and whether the entry goes before
    it or after its subtree (`mobilecore.MoveEntry`). It's named by ID,
    not index, since the Outline may hide closed siblings. A reorder
    whose anchor changed on the desktop waits for the desktop to merge
    it.
  - **Minimal diff.** The subtree's lines are cut and put back
    (`reorder`). Blank lines separating it from its neighbours go with
    it — the ones after it, or, for a file's last entry, which has none
    after it, the ones before — so blank-line spacing stays even.
  - **IDs.** `MoveEntry` returns the entry's new index path, and the
    Outline carries its expanded rows over (`Renumbering`, a removal
    and an insertion in the same list).
- **Agenda opens the Outline.** Tapping an Agenda entry switches to the
  Outline with the entry revealed (ancestors expanded, details open,
  scrolled to), leaving search and arranging: the agenda says what's
  due, and the outline shows it in context, among its siblings and
  under its project. `AppModel.focus` carries the entry ID across tabs,
  and the Outline clears it once revealed. Entries the Outline doesn't
  show (closed and hidden, or outside the outline files) keep opening
  in place. Search results work the same way: a tap dismisses search
  (the field too, not just its text, so the keyboard doesn't cover the
  outline) and reveals the entry. Search only finds entries in the
  outline's files, so every result has a place there: one closed and
  hidden turns on showing closed items first (`showClosedItems`) rather
  than opening in place — the point of the tap is seeing it in context.
- **Files as the tree's top layer.** The Outline was one List section
  per file, but SwiftUI's `onMove` can't cross sections, and filing an
  inbox item into a project file is the move people most want. So the
  Outline is one list: each file is a row (`FileRowView`) with a
  chevron, like an entry with children, and its entries hang one level
  in. Files start expanded (the view tracks `collapsedFiles`), and
  Collapse all collapses them too. Reference files follow the others,
  as "Reference · name".
  - **Moving between files.** A top-level entry's siblings, for a drag,
    are every file's top-level entries: it lands in the file whose rows
    the drop is among, before the first top-level entry at or after
    the drop, or after the last; in a collapsed or empty file, at the
    end. Only top-level entries cross files, so a level never changes
    and no stars are rewritten.
  - **Queue.** The same reorder `EntryMove`, with `ToFile`
    (`mobilecore.MoveEntryToFile`); with no `Anchor`, it goes at the end
    of the file. The replay (`applyFileMove`) cuts the subtree from one
    file and pastes it into the other, blank lines handled as for a
    reorder, and the commit stages both. It waits like a reorder if
    the entry or the anchor changed. Captures moved out of the inbox
    stay correct: they leave the queue by commit ancestry, not by
    finding their text in the inbox.
  - **IDs.** The entry's own expanded rows are carried to its new ID
    by prefix; the rest is a removal in one file and an insertion in
    the other (`Renumbering`).
- **Swipe actions.** Outside arranging (where swipes indent and
  outdent), swiping an Outline entry right offers its state, and left
  offers Edit. A swipe action can only be a plain button, so right
  shows up to three states as buttons, in their keyword colors
  (`quickStates`: for an open entry the first done keyword, which the
  full swipe sets, then the first two active ones; for a done entry the
  first three active ones; never the current state), and More, which
  opens a bottom sheet listing the keywords (`StatePickerSheet`; a confirmation
  dialog showed as a popover whose arrow pointed nowhere useful, and
  wouldn't scroll well with many keywords); Edit opens the edit form in a
  sheet (`EditEntrySheet`, wrapping the in-place `InlineEntryEditor`).
  It first opened the form in place, but the list keeps a row in its
  swipe state for about 0.7s after a swipe button is tapped, well after
  the buttons have gone, and a row that grows then is drawn in the
  wrong place (over the rows above it) until it snaps into position.
  Deferring the change (to the next run-loop turn, or by 350ms) or
  making it without animation didn't help — all were checked frame by
  frame in the simulator — so the form opens where the row doesn't
  resize. Delete is
  in the edit form, not a swipe: it's rare, and shouldn't be one
  gesture away. Reference entries have no state, so no right swipe.
  With both on swipes, the Outline's details lost their state menu and
  pencil (`EntryListRow.detailActions`), showing just the entry ("No
  details" when there's nothing but the title). The Agenda has no
  swipes, so details it opens in place keep them.
- **Deadlines on the line.** An Outline row shows its deadline at the
  end of its line, always, in the desktop outline's compact form
  (`D:11-02`; `OrgDate.compact`), as the title's `.trail` piece, so the
  title truncates before it ever hides. Rows with a subtitle (Agenda,
  search) already show their date there, and reference entries have
  none, as on the desktop.
- **Closing notes.** Choosing a done state for an entry that isn't done
  — from a swipe button, the state sheet or the Agenda's state menu —
  asks for an optional note first (`ClosingNotePrompt`, an alert with a
  text field), as desktop `r` does; Cancel leaves the state alone. The
  note rides on the state change (`StateOp.Note`, `SetState`'s `note`)
  and is logged on replay with the desktop's own helpers
  (`orgdate.ClosingNoteLines`, with `StateNoteHeading` for a repeating
  item) at the top of the body, right after a property drawer that opens
  it (`prependBody`), using the op's own time like CLOSED. A note on a
  change that doesn't close is ignored. Closing through the edit form's
  keyword picker doesn't ask.
- **Desktop applies `mobile`.** When the phone pushes into the
  org directory itself (a local `mobile` branch, not `origin/mobile`),
  each running desktop orgtd, polling every 2 s, moves `main` to
  `mobile`'s tip when that's a fast-forward, writing the files as a
  save does, and otherwise merges `mobile` into `main` with a
  two-parent commit (`gitstore.Store.ApplyBranch`; ../DESIGN.md §6).
  Either way the phone's tip is on `main` as pushed, and `DropMerged`
  sees it at the next Sync. A merge that collides waits for the user,
  whose status line says `phone changes conflict in todo.org —
  :resolve`; `:resolve` opens the merge tool and commits the result
  (`ResolveBranch`). It also waits while a file the move changes has
  uncommitted edits on disk, and the status line says so. With a
  separate server, merging `origin/mobile` is still by hand.
- **Nothing is dropped.** A queued change whose entry changed on `main`
  used to be dropped at the next rebuild, losing what the user typed.
  Now `Rebuild` first builds `mobile` on `origin/main`. If a change
  doesn't apply there, it builds the whole queue instead on
  `State.Base`, the commit the queue was made on, where everything
  applies, and lists those changes in `State.Waiting`. The app shows a
  banner ("Waiting for your computer to merge…") and its own version
  until then. `mobile` isn't a fast-forward then, so the desktop merges
  it, line by line, and the user resolves any real conflict there.
  `State.Base` is `origin/main` after every clean build. When a pushed
  tip built on it is merged, it moves to that tip, since the rest of
  the queue was made on top of it. If the queue doesn't apply on
  `State.Base` either, Sync fails with an error and keeps every change
  queued rather than drop one. A state file from before `State.Base`
  existed takes it as where local `mobile` left `origin/main`.
