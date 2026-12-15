package ui

import (
	tea "github.com/charmbracelet/bubbletea"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sburnett/orgtd/internal/meetings"
	"github.com/sburnett/orgtd/internal/org"
)

// commitCaptureAndPickMeeting simulates a "gX" capture session's editor
// finishing with body, preserving thenPickMeeting the way
// startCaptureAndPickMeeting itself records it — mirrors commitTentative
// (insert_test.go)/commitCaptureRollback (capture_test.go), neither of
// which sets thenPickMeeting.
func commitCaptureAndPickMeeting(t *testing.T, m Model, body string) Model {
	t.Helper()
	if m.ins.insert == nil || !m.ins.insert.thenPickMeeting {
		t.Fatalf("insert session isn't a gX capture")
	}
	return finishInsertWith(t, m, body)
}

func TestGXOpensMeetingPickerAfterCaptureCommits(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "X")
	captured := m.currentHeadline()
	if captured == nil {
		t.Fatalf("gX didn't start a capture (no tentative headline)")
	}

	m = commitCaptureAndPickMeeting(t, m, "Discuss rollout plan\n")

	if !inMeetingSlot(m) {
		t.Fatalf("mode = %v, want insert mode on the meeting slot after capture commits", m.mode)
	}
	target := m.currentHeadline()
	if target == nil || target.Title != "Discuss rollout plan" {
		t.Fatalf("meeting picker's target = %+v, want the just-captured entry", target)
	}

	m = pickMeeting(m)
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want %q", got, "series-standup")
	}
}

func TestGXWithNoRecurringMeetingsStillCapturesButSkipsPicker(t *testing.T) {
	ws := loadFixture(t)
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "X")
	m = commitCaptureAndPickMeeting(t, m, "Discuss rollout plan\n")

	if inMeetingSlot(m) {
		t.Fatalf("meeting picker opened with nothing to offer")
	}
	if m.currentHeadline() == nil || m.currentHeadline().Title != "Discuss rollout plan" {
		t.Errorf("capture itself should still have committed; currentHeadline = %+v", m.currentHeadline())
	}
	if m.message == "" {
		t.Errorf("expected a status message explaining there's nothing to attach")
	}
}

func TestGXCancelledCaptureNeverOpensPicker(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "X")
	m = commitCaptureAndPickMeeting(t, m, "") // empty body: rollback, not commit

	if inMeetingSlot(m) {
		t.Fatalf("meeting picker opened even though the capture itself was cancelled")
	}
}

func TestGXIsTwoKeyChordNotSingleG(t *testing.T) {
	ws := loadFixture(t)
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	if inMeetingSlot(m) {
		t.Fatalf("single g opened anything")
	}
	if m.chord != "g" {
		t.Errorf("expected chord after a single g")
	}
}

func TestGMWithNoRecurringMeetingsShowsMessage(t *testing.T) {
	ws := loadFixture(t)
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if m.mode != normalMode {
		t.Fatalf("mode = %v, want normalMode (nothing to pick)", m.mode)
	}
	if m.message == "" {
		t.Errorf("expected a status message explaining there's nothing to attach")
	}
}

func TestGMIsTwoKeyChordNotSingleG(t *testing.T) {
	ws := loadFixture(t)
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	if inMeetingSlot(m) {
		t.Fatalf("single g opened the meeting picker")
	}
	if m.chord != "g" {
		t.Errorf("expected chord after a single g")
	}
}

func TestGMOpensPickerWithDedupedRecurringSeries(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("standup-2", "series-standup", "Weekly Standup", now.Add(7*24*time.Hour), now.Add(7*24*time.Hour+30*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if !inMeetingSlot(m) {
		t.Fatalf("mode = %v, want insert mode on the meeting slot", m.mode)
	}
	if len(m.ins.meet.candidates) != 2 {
		t.Fatalf("candidates = %d, want 2 (deduped by series)", len(m.ins.meet.candidates))
	}
	// Chronological: Standup's soonest instance (in 1h) sorts before
	// Planning's (in 2h).
	if m.ins.meet.candidates[0].ID != "series-standup" {
		t.Errorf("candidates[0] = %+v, want series-standup first (sooner)", m.ins.meet.candidates[0])
	}
	if m.ins.meet.candidates[1].ID != "series-planning" {
		t.Errorf("candidates[1] = %+v, want series-planning second", m.ins.meet.candidates[1])
	}
}

// TestGMDefaultPrefersInProgressInstanceOverAFutureInstanceOfSameSeries
// is a regression test for a real bug: a daily recurring series
// typically has more than one instance synced at once (today's plus
// tomorrow's, say), and picking the series' single "representative"
// occurrence by start time alone ("soonest upcoming wins") treated
// today's already-started occurrence as simply "past", losing it to
// tomorrow's not-yet-started one — so the series never registered as
// in progress at all, and "gM" defaulted to the next meeting instead of
// the one actually happening right now.
func TestGMDefaultPrefersInProgressInstanceOverAFutureInstanceOfSameSeries(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			// series-standup has two instances synced at once: today's,
			// already in progress (started 5m ago, ends in 25m), and
			// tomorrow's, not yet started.
			recurringCalendarEventHeadline("standup-today", "series-standup", "Weekly Standup", now.Add(-5*time.Minute), now.Add(25*time.Minute)),
			recurringCalendarEventHeadline("standup-tomorrow", "series-standup", "Weekly Standup", now.Add(24*time.Hour), now.Add(24*time.Hour+30*time.Minute)),
			// A second series, further out and not in progress, to
			// confirm the in-progress one still sorts ahead of it.
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if len(m.ins.meet.candidates) != 2 {
		t.Fatalf("candidates = %d, want 2 (deduped by series)", len(m.ins.meet.candidates))
	}
	highlighted := m.ins.meet.candidates[m.ins.meet.hl]
	if highlighted.ID != "series-standup" {
		t.Fatalf("default highlight = %q, want series-standup (its today instance is in progress)", highlighted.ID)
	}
	// GCAL_START round-trips through RFC3339 (second precision), so
	// compare at that resolution rather than requiring an exact Equal.
	if when := highlighted.When; when.Unix() != now.Add(-5*time.Minute).Unix() {
		t.Errorf("default highlight's when = %v, want today's already-started instance (%v), not tomorrow's", when, now.Add(-5*time.Minute))
	}
}

// TestGMDefaultsToShortestInProgressMeeting covers the "gM" default
// selection policy: when more than one candidate's representative
// occurrence is currently in progress, the shortest one (soonest to
// end) is highlighted first — not just whichever started or was synced
// first — so a quick standup you're nominally "in" right now doesn't
// get buried under an hours-long meeting that's also technically
// ongoing. The candidate list itself (m.ins.meet.candidates) stays
// chronological regardless — see TestGMOpensPickerWithDedupedRecurringSeries
// and meetings.Index.Candidates — it's only the default highlight
// (m.ins.meet.hl) that follows this policy.
func TestGMDefaultsToShortestInProgressMeeting(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			// Long meeting: started 2h ago, ends in 1h (3h total) — in progress.
			recurringCalendarEventHeadline("offsite-1", "series-offsite", "Team Offsite", now.Add(-2*time.Hour), now.Add(time.Hour)),
			// Short meeting: started 10m ago, ends in 5m (15m total) — also in progress, and shorter.
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(-10*time.Minute), now.Add(5*time.Minute)),
			// Not in progress yet: starts in 20 minutes.
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(20*time.Minute), now.Add(50*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if len(m.ins.meet.candidates) != 3 {
		t.Fatalf("candidates = %d, want 3", len(m.ins.meet.candidates))
	}
	// Chronological: offsite started earliest (2h ago), then standup
	// (10m ago), then planning (starts in 20m).
	if got := m.ins.meet.candidates[0].ID; got != "series-offsite" {
		t.Errorf("candidates[0] = %q, want series-offsite (starts earliest)", got)
	}
	if got := m.ins.meet.candidates[1].ID; got != "series-standup" {
		t.Errorf("candidates[1] = %q, want series-standup", got)
	}
	if got := m.ins.meet.candidates[2].ID; got != "series-planning" {
		t.Errorf("candidates[2] = %q, want series-planning last (starts latest)", got)
	}
	if got := m.ins.meet.candidates[m.ins.meet.hl].ID; got != "series-standup" {
		t.Errorf("default highlight = %q, want series-standup (shortest in-progress meeting)", got)
	}
}

// TestGMDefaultsToNextStartTimeWhenNothingInProgress mirrors
// TestGMOpensPickerWithDedupedRecurringSeries but names the policy
// explicitly: with no candidate currently in progress, the default
// falls back to whichever starts soonest.
func TestGMDefaultsToNextStartTimeWhenNothingInProgress(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if got := m.ins.meet.candidates[m.ins.meet.hl].ID; got != "series-standup" {
		t.Errorf("default highlight = %q, want series-standup (starts sooner, nothing in progress)", got)
	}
}

// TestGMInProgressButOnlyMaybeDoesNotOutrankAcceptedUpcoming covers the
// amendment to the "in progress" boost: a meeting that's currently
// running but only RSVP'd "maybe" (tentative) to no longer gets
// meetings.Less's top-tier treatment — it falls back to
// meetings.Less like anything else not in progress, so a
// meeting starting soon that was actually accepted isn't buried under
// one the user merely tentatively joined.
func TestGMInProgressButOnlyMaybeDoesNotOutrankAcceptedUpcoming(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	tentativeInProgress := withResponseStatus(
		recurringCalendarEventHeadline("maybe-1", "series-maybe", "Cross-team Sync", now.Add(-50*time.Minute), now.Add(10*time.Minute)),
		"tentative",
	)
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			tentativeInProgress,
			// Starts in 5 minutes, much closer to now than the
			// tentative meeting's own start (50m ago) — so it wins the
			// meetings.Less fallback both are now judged by.
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(5*time.Minute), now.Add(20*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if got := m.ins.meet.candidates[m.ins.meet.hl].ID; got != "series-standup" {
		t.Errorf("default highlight = %q, want series-standup (the in-progress meeting was only a \"maybe\")", got)
	}
}

// TestGMAcceptedInProgressStillOutranksMaybeInProgress confirms the
// converse: when both candidates are in progress, only the accepted one
// gets the boost, even if the "maybe" one would otherwise win on
// duration (shorter-in-progress-wins — see TestGMDefaultsToShortestInProgressMeeting).
func TestGMAcceptedInProgressStillOutranksMaybeInProgress(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	// Shorter, but only a "maybe" — must not win despite the
	// shortest-in-progress-wins tiebreak.
	tentative := withResponseStatus(
		recurringCalendarEventHeadline("maybe-1", "series-maybe", "Cross-team Sync", now.Add(-5*time.Minute), now.Add(2*time.Minute)),
		"tentative",
	)
	// Longer, but actually accepted.
	accepted := recurringCalendarEventHeadline("offsite-1", "series-offsite", "Team Offsite", now.Add(-time.Hour), now.Add(time.Hour))
	ws.Files = append(ws.Files, &org.File{
		Path:      filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{tentative, accepted},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if got := m.ins.meet.candidates[m.ins.meet.hl].ID; got != "series-offsite" {
		t.Errorf("default highlight = %q, want series-offsite (accepted; the shorter meeting was only a \"maybe\")", got)
	}
}

// TestGMRecentlyEndedMeetingRanksNearTop covers the reported gap:
// attaching an entry to a meeting that just ended (so it's no longer
// in progress) should be easy — the just-ended meeting must outrank a
// meeting that's merely upcoming but much further off, even though
// "upcoming" used to always beat "past" outright.
func TestGMRecentlyEndedMeetingRanksNearTop(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			// Ended 2 minutes ago.
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(-32*time.Minute), now.Add(-2*time.Minute)),
			// Starts in a week — upcoming, but far less relevant than the
			// meeting that just wrapped up.
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(7*24*time.Hour), now.Add(7*24*time.Hour+time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if got := m.ins.meet.candidates[m.ins.meet.hl].ID; got != "series-standup" {
		t.Errorf("default highlight = %q, want series-standup (just ended, closer to now than a week-off meeting)", got)
	}
}

func TestGMFilterNarrowsBySubstring(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")

	m = typeKeys(m, "plan")

	matches := meetings.Filter(m.ins.meet.candidates, m.ins.meet.filter)
	if len(matches) != 1 || matches[0].ID != "series-planning" {
		t.Fatalf("filtered matches = %+v, want just series-planning", matches)
	}
}

// TestGMFilterAlsoMatchesAttendeeTag covers matching on an attendee tag
// (e.g. "@alice", the same tag :sync-calendar stamps on for Tag-based
// meeting links — see README.md) rather than only the title, so typing an
// attendee's name finds a meeting whose title doesn't happen to mention
// them.
func TestGMFilterAlsoMatchesAttendeeTag(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	standup := recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute))
	standup.Tags = append(standup.Tags, "@alice")
	planning := recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour))
	planning.Tags = append(planning.Tags, "@bob")
	ws.Files = append(ws.Files, &org.File{
		Path:      filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{standup, planning},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")

	m = typeKeys(m, "alice")

	matches := meetings.Filter(m.ins.meet.candidates, m.ins.meet.filter)
	if len(matches) != 1 || matches[0].ID != "series-standup" {
		t.Fatalf("filtered matches = %+v, want just series-standup", matches)
	}
}

// TestGMFilterIgnoresRecurringSystemTag covers that the "recurring" tag
// every recurring occurrence carries (meetings.SeriesTag) never counts as a
// filter match on its own — it's noise stamped onto every series, not a
// meaningful attendee, so typing "recurring" shouldn't match every
// recurring meeting synced.
func TestGMFilterIgnoresRecurringSystemTag(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")

	m = typeKeys(m, "recurring")

	matches := meetings.Filter(m.ins.meet.candidates, m.ins.meet.filter)
	if len(matches) != 0 {
		t.Fatalf("filtered matches = %+v, want none", matches)
	}
}

func TestGMEnterAttachesHighlightedMeeting(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m, _ = sendKeyCmd(m, "enter")

	if !inMeetingSlot(m) {
		t.Fatalf("Enter left the meeting slot; it should stay for more, as gt does")
	}
	if drawn := drawnInsert(m); !strings.Contains(drawn, ":MEETINGS: [Weekly Standup] [") {
		t.Errorf("drawn line after Enter:\n%s", drawn)
	}
	m = press(m, tea.KeyEsc)
	if m.mode != normalMode {
		t.Fatalf("mode = %v, want normalMode after Esc", m.mode)
	}
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want %q", got, "series-standup")
	}
	wantLink := "[[https://calendar.google.com/event?eid=standup-1][Weekly Standup]]"
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"]; got != wantLink {
		t.Errorf("GCAL_RECURRING_EVENT_LINKS = %q, want %q", got, wantLink)
	}
}

// TestGMOffersOneOffEvent covers the reported gap: a one-time (no
// GCAL_RECURRING_EVENT_ID) calendar event should still show up as a
// "gM" candidate, keyed by its own GCAL_EVENT_ID rather than a series
// ID.
func TestGMOffersOneOffEvent(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			oneOffCalendarEventHeadline("kickoff-1", "Client Kickoff", now.Add(time.Hour), now.Add(2*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if !inMeetingSlot(m) {
		t.Fatalf("mode = %v, want insert mode on the meeting slot", m.mode)
	}
	if len(m.ins.meet.candidates) != 1 {
		t.Fatalf("candidates = %d, want 1", len(m.ins.meet.candidates))
	}
	c := m.ins.meet.candidates[0]
	if c.Title != "Client Kickoff" {
		t.Errorf("candidate title = %q, want %q", c.Title, "Client Kickoff")
	}
	if c.ID != "kickoff-1" {
		t.Errorf("candidate id = %q, want the event's own GCAL_EVENT_ID %q", c.ID, "kickoff-1")
	}
	if c.Kind != meetings.OneOff {
		t.Errorf("candidate kind = %v, want meetings.OneOff", c.Kind)
	}
}

// TestGMAttachOneOffEventUsesEventProperties is the write-side
// counterpart to TestGMOffersOneOffEvent: attaching a one-off event
// must land on GCAL_EVENT_IDS/GCAL_EVENT_LINKS, not the
// GCAL_RECURRING_EVENT_IDS/LINKS pair a recurring series uses — the two
// are independent, so an entry could in principle be attached to both a
// recurring series and an unrelated one-off event at once.
func TestGMAttachOneOffEventUsesEventProperties(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			oneOffCalendarEventHeadline("kickoff-1", "Client Kickoff", now.Add(time.Hour), now.Add(2*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = pickMeeting(m)

	if got := m.currentHeadline().Properties["GCAL_EVENT_IDS"]; got != "kickoff-1" {
		t.Errorf("GCAL_EVENT_IDS = %q, want %q", got, "kickoff-1")
	}
	wantLink := "[[https://calendar.google.com/event?eid=kickoff-1][Client Kickoff]]"
	if got := m.currentHeadline().Properties["GCAL_EVENT_LINKS"]; got != wantLink {
		t.Errorf("GCAL_EVENT_LINKS = %q, want %q", got, wantLink)
	}
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; ok {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want untouched (this is a one-off event)", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"])
	}
}

// TestGMEnterOnAttachedOneOffEventDetaches mirrors
// TestGMEnterOnAttachedMeetingDetaches for a one-off event.
func TestGMEnterOnAttachedOneOffEventDetaches(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			oneOffCalendarEventHeadline("kickoff-1", "Client Kickoff", now.Add(time.Hour), now.Add(2*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	target := m.currentHeadline()
	target.SetProperty("GCAL_EVENT_IDS", "kickoff-1")
	target.SetProperty("GCAL_EVENT_LINKS", "[[https://calendar.google.com/event?eid=kickoff-1][Client Kickoff]]")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = pickMeeting(m)

	if _, ok := m.currentHeadline().Properties["GCAL_EVENT_IDS"]; ok {
		t.Errorf("GCAL_EVENT_IDS = %q, want removed after re-selecting an attached one-off event", m.currentHeadline().Properties["GCAL_EVENT_IDS"])
	}
	if _, ok := m.currentHeadline().Properties["GCAL_EVENT_LINKS"]; ok {
		t.Errorf("GCAL_EVENT_LINKS = %q, want removed along with the ID", m.currentHeadline().Properties["GCAL_EVENT_LINKS"])
	}
}

// TestGMOneOffAndRecurringCandidatesCoexist confirms both kinds appear
// together in the same picker, independently selectable by title.
func TestGMOneOffAndRecurringCandidatesCoexist(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			oneOffCalendarEventHeadline("kickoff-1", "Client Kickoff", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	if len(m.ins.meet.candidates) != 2 {
		t.Fatalf("candidates = %d, want 2 (one recurring, one one-off)", len(m.ins.meet.candidates))
	}

	m = typeKeys(m, "kickoff")
	matches := meetings.Filter(m.ins.meet.candidates, m.ins.meet.filter)
	if len(matches) != 1 || matches[0].Title != "Client Kickoff" {
		t.Fatalf("filtered matches = %+v, want just Client Kickoff", matches)
	}
	m = pickMeeting(m)

	if got := m.currentHeadline().Properties["GCAL_EVENT_IDS"]; got != "kickoff-1" {
		t.Errorf("GCAL_EVENT_IDS = %q, want %q", got, "kickoff-1")
	}
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; ok {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want untouched (only the one-off event was picked)", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"])
	}
}

// TestGMAttachOneOffEventIsUndoable mirrors TestGMAttachIsUndoable for
// a one-off event.
func TestGMAttachOneOffEventIsUndoable(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			oneOffCalendarEventHeadline("kickoff-1", "Client Kickoff", now.Add(time.Hour), now.Add(2*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = pickMeeting(m)
	if got := m.currentHeadline().Properties["GCAL_EVENT_IDS"]; got != "kickoff-1" {
		t.Fatalf("setup: GCAL_EVENT_IDS = %q, want kickoff-1", got)
	}

	m = sendKey(m, "u")
	if _, ok := m.currentHeadline().Properties["GCAL_EVENT_IDS"]; ok {
		t.Errorf("after undo, GCAL_EVENT_IDS = %q, want removed", m.currentHeadline().Properties["GCAL_EVENT_IDS"])
	}
	if _, ok := m.currentHeadline().Properties["GCAL_EVENT_LINKS"]; ok {
		t.Errorf("after undo, GCAL_EVENT_LINKS = %q, want removed too", m.currentHeadline().Properties["GCAL_EVENT_LINKS"])
	}

	m = sendKey(m, "ctrl+r")
	if got := m.currentHeadline().Properties["GCAL_EVENT_IDS"]; got != "kickoff-1" {
		t.Errorf("after redo, GCAL_EVENT_IDS = %q, want kickoff-1", got)
	}
	wantLink := "[[https://calendar.google.com/event?eid=kickoff-1][Client Kickoff]]"
	if got := m.currentHeadline().Properties["GCAL_EVENT_LINKS"]; got != wantLink {
		t.Errorf("after redo, GCAL_EVENT_LINKS = %q, want %q", got, wantLink)
	}
}

func TestGMEnterOnAttachedMeetingDetaches(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	target := m.currentHeadline()
	target.SetProperty("GCAL_RECURRING_EVENT_IDS", "series-standup")
	target.SetProperty("GCAL_RECURRING_EVENT_LINKS", "[[https://calendar.google.com/event?eid=standup-1][Weekly Standup]]")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = pickMeeting(m)

	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; ok {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want removed after re-selecting an attached meeting", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"])
	}
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"]; ok {
		t.Errorf("GCAL_RECURRING_EVENT_LINKS = %q, want removed along with the ID", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"])
	}
}

// TestGMAttachDetachKeepsIDsAndLinksAligned attaches two series, then
// detaches the first one — the important correctness case for the
// index-aligned pairing buildMeetingAttachAction relies on: removing an
// entry from the middle (or start) of both lists must remove the right
// link, not just the right ID, leaving the second series' own link
// intact and still correctly paired with its ID.
func TestGMAttachDetachKeepsIDsAndLinksAligned(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	// Attach standup, then planning (in that order).
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "standup")
	m = pickMeeting(m)
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "planning")
	m = pickMeeting(m)

	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup series-planning" {
		t.Fatalf("setup: GCAL_RECURRING_EVENT_IDS = %q, want series-standup series-planning", got)
	}

	// Detach standup (the first of the two) by re-selecting it.
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "standup")
	m = pickMeeting(m)

	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-planning" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want just series-planning", got)
	}
	wantLink := "[[https://calendar.google.com/event?eid=planning-1][Sprint Planning]]"
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"]; got != wantLink {
		t.Errorf("GCAL_RECURRING_EVENT_LINKS = %q, want just Sprint Planning's link (not Standup's, and not misaligned)", got)
	}
}

func TestGMEnterPreservesOtherAttachedMeetings(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	target := m.currentHeadline()
	target.SetProperty("GCAL_RECURRING_EVENT_IDS", "series-planning")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "standup")
	m = pickMeeting(m)

	got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]
	if got != "series-planning series-standup" && got != "series-standup series-planning" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want both series present", got)
	}
}

func TestGMEscCancelsWithoutChangingProperty(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m, _ = sendKeyCmd(m, "esc")

	if m.mode != normalMode {
		t.Fatalf("mode = %v, want normalMode after Esc", m.mode)
	}
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; ok {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want untouched after Esc", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"])
	}
}

func TestGMAttachIsUndoable(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = pickMeeting(m)
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup" {
		t.Fatalf("setup: GCAL_RECURRING_EVENT_IDS = %q, want series-standup", got)
	}

	m = sendKey(m, "u")
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; ok {
		t.Errorf("after undo, GCAL_RECURRING_EVENT_IDS = %q, want removed", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"])
	}
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"]; ok {
		t.Errorf("after undo, GCAL_RECURRING_EVENT_LINKS = %q, want removed too", m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"])
	}

	m = sendKey(m, "ctrl+r")
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; got != "series-standup" {
		t.Errorf("after redo, GCAL_RECURRING_EVENT_IDS = %q, want series-standup", got)
	}
	wantLink := "[[https://calendar.google.com/event?eid=standup-1][Weekly Standup]]"
	if got := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_LINKS"]; got != wantLink {
		t.Errorf("after redo, GCAL_RECURRING_EVENT_LINKS = %q, want %q", got, wantLink)
	}
}

func TestGMArrowKeysMoveHighlight(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if m.ins.meet.hl != 0 {
		t.Fatalf("initial hl = %d, want 0", m.ins.meet.hl)
	}
	m, _ = sendKeyCmd(m, "down")
	if m.ins.meet.hl != 1 {
		t.Errorf("after down, hl = %d, want 1", m.ins.meet.hl)
	}
	m, _ = sendKeyCmd(m, "down")
	if m.ins.meet.hl != 1 {
		t.Errorf("down past the last candidate = %d, want clamped to 1", m.ins.meet.hl)
	}
	m, _ = sendKeyCmd(m, "up")
	if m.ins.meet.hl != 0 {
		t.Errorf("after up, hl = %d, want 0", m.ins.meet.hl)
	}
}

func TestGMTypedLettersFilterRatherThanNavigate(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("jam-1", "series-jam", "Jam session", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")

	// "j" and "k" must filter (a meeting title can legitimately contain
	// either), unlike the status picker where they navigate.
	m = typeKeys(m, "jam")
	if m.ins.meet.filter != "jam" {
		t.Errorf("filter = %q, want %q (j/k should filter here, not navigate)", m.ins.meet.filter, "jam")
	}
	matches := meetings.Filter(m.ins.meet.candidates, m.ins.meet.filter)
	if len(matches) != 1 || matches[0].ID != "series-jam" {
		t.Errorf("filtered matches = %+v, want just series-jam", matches)
	}
}

// TestMeetingCandidatesShowInInfoBuffer guards the info buffer's
// "Meetings:" section while the caret is on the meetings line's slot:
// every synced meeting matching the filter, one per line, with
// "(attached)" on those already on the line.
func TestMeetingCandidatesShowInInfoBuffer(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m.currentHeadline().SetProperty("GCAL_RECURRING_EVENT_IDS", "series-standup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")

	var bufLines []string
	for _, l := range m.infoBufferLines() {
		bufLines = append(bufLines, stripANSI(l))
	}
	if !containsSubstring(bufLines, "Meetings:") {
		t.Errorf("info buffer missing \"Meetings:\" section: %#v", bufLines)
	}
	if !containsSubstring(bufLines, "Weekly Standup  (attached)") {
		t.Errorf("info buffer missing the attached candidate: %#v", bufLines)
	}
}

// TestMeetingPickerHighlightsCurrentCandidateInInfoBuffer guards that the
// highlighted candidate (hl) is the one actually marked
// (cursorStyle's background tint) among the info buffer's "Attach
// meeting:" lines, not just tracked internally.
func TestMeetingPickerHighlightsCurrentCandidateInInfoBuffer(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
			recurringCalendarEventHeadline("planning-1", "series-planning", "Sprint Planning", now.Add(2*time.Hour), now.Add(3*time.Hour)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m, _ = sendKeyCmd(m, "down")

	var highlightedLine string
	for _, l := range m.insertMeetingLines() {
		if strings.Contains(l, cursorStyleSGR()) {
			highlightedLine = l
		}
	}
	if highlightedLine == "" {
		t.Fatalf("no cursorStyle-highlighted candidate line found")
	}
	if !strings.Contains(stripANSI(highlightedLine), "Sprint Planning") {
		t.Errorf("highlighted line = %q, want it to be Sprint Planning", stripANSI(highlightedLine))
	}
}

func TestMeetingFilterWithNoMatchesShowsNothingAndEnterKeepsSlot(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "zzz-no-match")

	if lines := m.insertMeetingLines(); lines != nil {
		t.Errorf("insertMeetingLines = %q, want none", lines)
	}
	m, _ = sendKeyCmd(m, "enter")
	if !inMeetingSlot(m) {
		t.Errorf("Enter with nothing matching left the slot")
	}
	if !strings.Contains(m.message, "No meeting matches") {
		t.Errorf("message = %q, want it to say nothing matches", m.message)
	}
}

// TestMeetingColumnBlankWhenNoMeetingAttached covers the baseline for
// meetingColumn: an entry with neither GCAL_RECURRING_EVENT_IDS nor
// GCAL_EVENT_IDS set shows a blank gutter column, same as no mark, no
// lock, and no dirty marker.
func TestMeetingColumnBlankWhenNoMeetingAttached(t *testing.T) {
	h := &org.Headline{Level: 1, Keyword: "TODO", Title: "Plain entry"}
	m := Model{}
	line := []rune(stripANSI(m.renderRow(row{headline: h})))
	if len(line) < 3 || line[2] != ' ' {
		t.Errorf("row = %q, want the meeting column (index 2) blank", string(line))
	}
}

// TestMeetingColumnShowsForRecurringAttachment and
// TestMeetingColumnShowsForOneOffAttachment cover meetingColumn's core
// job — surfacing "this entry has a meeting attached" on the row
// itself, without opening $EDITOR to check the property drawer — for
// each of the two property pairs "gM" can write.
func TestMeetingColumnShowsForRecurringAttachment(t *testing.T) {
	h := &org.Headline{Level: 1, Keyword: "TODO", Title: "Prep for standup"}
	h.SetProperty("GCAL_RECURRING_EVENT_IDS", "series-standup")
	m := Model{}
	line := []rune(stripANSI(m.renderRow(row{headline: h})))
	if len(line) < 3 || line[2] != '▣' {
		t.Errorf("row = %q, want the meeting column (index 2) to show ▣", string(line))
	}
}

func TestMeetingColumnShowsForOneOffAttachment(t *testing.T) {
	h := &org.Headline{Level: 1, Keyword: "TODO", Title: "Bring the deck"}
	h.SetProperty("GCAL_EVENT_IDS", "kickoff-1")
	m := Model{}
	line := []rune(stripANSI(m.renderRow(row{headline: h})))
	if len(line) < 3 || line[2] != '▣' {
		t.Errorf("row = %q, want the meeting column (index 2) to show ▣", string(line))
	}
}

// TestMeetingColumnUsesCustomIcon covers WithMeetingIcon actually
// changing what meetingColumn draws, not just the config file's own
// parsing/merging — a custom character should show up in the gutter
// verbatim.
func TestMeetingColumnUsesCustomIcon(t *testing.T) {
	h := &org.Headline{Level: 1, Keyword: "TODO", Title: "Prep for standup"}
	h.SetProperty("GCAL_RECURRING_EVENT_IDS", "series-standup")
	ws := agendaFixture(t, "")
	m := New(ws, WithMeetingIcon("%", "5"))
	line := []rune(stripANSI(m.renderRow(row{headline: h})))
	if len(line) < 3 || line[2] != '%' {
		t.Errorf("row = %q, want the meeting column (index 2) to show the custom icon %%", string(line))
	}
}

// TestGMAttachShowsMeetingColumnImmediately is the end-to-end version:
// after attaching a meeting via "gM", the entry's outline row shows the
// meeting column right away — no need to reopen or edit the entry to
// confirm the attachment took.
func TestGMAttachShowsMeetingColumnImmediately(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	idx := findRow(t, m, "Call the vet about Fido's checkup")
	m.cursor = idx

	before := []rune(stripANSI(m.renderRow(m.rows[idx])))
	if len(before) < 3 || before[2] != ' ' {
		t.Fatalf("setup: row = %q, want the meeting column blank before attaching", string(before))
	}

	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = pickMeeting(m)

	after := []rune(stripANSI(m.renderRow(m.rows[idx])))
	if len(after) < 3 || after[2] != '▣' {
		t.Errorf("row after gM attach = %q, want the meeting column to show ▣", string(after))
	}
}

func TestGMRefusesOnImmutableEntry(t *testing.T) {
	ws := loadFixture(t)
	now := time.Now()
	ws.Files = append(ws.Files, &org.File{
		Path: filepath.Join(ws.Dir, ".calendar.org"),
		Headlines: []*org.Headline{
			recurringCalendarEventHeadline("standup-1", "series-standup", "Weekly Standup", now.Add(time.Hour), now.Add(90*time.Minute)),
		},
	})
	m := New(ws)
	m.cursor = findRow(t, m, "Call the vet about Fido's checkup")
	h := m.currentHeadline()
	m.immutable[h] = true

	m = sendKey(m, "g")
	m = sendKey(m, "M")

	if inMeetingSlot(m) {
		t.Errorf("gM opened the picker on a locked entry")
	}
}

// inMeetingSlot reports whether m is in insert mode with the caret on
// the meetings line's slot, as "gM" leaves it.
func inMeetingSlot(m Model) bool {
	e := m.ins.meet
	return m.mode == insertMode && e != nil && e.active && e.idx == len(e.refs)
}

// pickMeeting chooses the highlighted meeting in a "gM" session and
// leaves insert mode, applying it.
func pickMeeting(m Model) Model {
	m, _ = sendKeyCmd(m, "enter")
	return press(m, tea.KeyEsc)
}

// TestGMChoosesSeveralMeetingsInOneSession: like "gt", Enter keeps the
// session going, and Esc applies every choice as one undo step.
func TestGMChoosesSeveralMeetingsInOneSession(t *testing.T) {
	m, _ := meetingsModel(t)
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "standup")
	m, _ = sendKeyCmd(m, "enter")
	m = typeKeys(m, "planning")
	m, _ = sendKeyCmd(m, "enter")
	if lines := stripANSI(strings.Join(m.insertMeetingLines(), "\n")); strings.Count(lines, "(attached)") != 2 {
		t.Errorf("list should mark both chosen meetings attached:\n%s", lines)
	}
	m = press(m, tea.KeyEsc)

	if got := attachedIDsOf(m.currentHeadline()); got != "series-standup series-planning" {
		t.Errorf("GCAL_RECURRING_EVENT_IDS = %q, want both", got)
	}
	if got := len(m.history.actions); got != 1 {
		t.Errorf("undo stack = %d, want the session as one step", got)
	}
	m = sendKey(m, "u")
	if _, ok := m.currentHeadline().Properties["GCAL_RECURRING_EVENT_IDS"]; ok {
		t.Errorf("undo left meetings attached")
	}
}

// TestGMEnterKeepsChosenMeetingHighlighted: after Enter clears the
// filter, the meeting just toggled stays highlighted, so its
// "(attached)" mark can be seen to change.
func TestGMEnterKeepsChosenMeetingHighlighted(t *testing.T) {
	m, _ := meetingsModel(t)
	m = sendKey(m, "g")
	m = sendKey(m, "M")
	m = typeKeys(m, "planning")
	m, _ = sendKeyCmd(m, "enter")
	matches, i := m.meetingMatches()
	if i < 0 || matches[i].ID != "series-planning" {
		t.Errorf("highlighted = %d of %+v, want Sprint Planning", i, matches)
	}
}

func attachedIDsOf(h *org.Headline) string {
	return h.Properties["GCAL_RECURRING_EVENT_IDS"]
}
