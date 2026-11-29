package server

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"testing"
)

// sugSession builds an approved session from "userID:pull" pairs, where pull is
// m (must), w (want) or c (curious).
func sugSession(id, slot string, people ...string) rawBreakoutSession {
	s := rawBreakoutSession{ID: id, Status: breakoutStatusApproved, Access: breakoutAccessOpen, SlotID: slot}
	for _, spec := range people {
		user, pull := spec[:len(spec)-2], spec[len(spec)-1]
		p := BreakoutPerson{PersonRef: PersonRef{ID: user, Name: user}, Attendance: breakoutAttendYes}
		switch pull {
		case 'm':
			p.Interest = breakoutInterestMust
		case 'w':
			p.Interest = breakoutInterestWant
		case 'c':
			p.Interest = breakoutInterestCurious
		}
		s.People = append(s.People, p)
	}
	return s
}

// sugApply returns the sessions with the suggested slots written in, so the
// clash rule the organizers see can be run on the result.
func sugApply(sessions []rawBreakoutSession, placement map[string]string) []rawBreakoutSession {
	out := append([]rawBreakoutSession{}, sessions...)
	for i := range out {
		if slot, ok := placement[out[i].ID]; ok {
			out[i].SlotID = slot
		}
	}
	return out
}

func TestBreakoutPullAndOverlapCost(t *testing.T) {
	pull := func(role, interest, decision, attendance string) int {
		return breakoutPull(BreakoutPerson{Role: role, Interest: interest, Decision: decision, Attendance: attendance})
	}
	if got := pull("driver", "", "", "yes"); got != breakoutPullMust {
		t.Errorf("driver pull = %d", got)
	}
	if got := pull("", "must", "", "pending"); got != breakoutPullMust {
		t.Errorf("a pending must-request still pulls as must, got %d", got)
	}
	if got := pull("", "", "approved", "yes"); got != breakoutPullWant {
		t.Errorf("an assigned person pulls as want, got %d", got)
	}
	if got := pull("", "curious", "", "yes"); got != breakoutPullCurious {
		t.Errorf("curious pull = %d", got)
	}
	if got := pull("driver", "must", "declined", "no"); got != 0 {
		t.Errorf("a declined person pulls nothing, got %d", got)
	}
	if breakoutOverlapCost(3, 3) != breakoutHardClashCost || breakoutOverlapCost(3, 2) != 6 || breakoutOverlapCost(1, 1) != 1 {
		t.Error("overlap cost table changed")
	}
}

func TestSuggestSeparatesMustClashes(t *testing.T) {
	// A chain a–b–c–d: every neighbour pair shares a must-person. Two slots are
	// enough (a,c | b,d), and the greedy pass alone must find it.
	sessions := []rawBreakoutSession{
		sugSession("a", "", "u1:m"),
		sugSession("b", "", "u1:m", "u2:m"),
		sugSession("c", "", "u2:m", "u3:m"),
		sugSession("d", "", "u3:m"),
	}
	got := suggestBreakoutPlacement(sessions, []string{"s1", "s2"}, false)
	if len(got) != 4 {
		t.Fatalf("every approved session gets a slot, got %v", got)
	}
	if c := breakoutConflicts(sugApply(sessions, got)); len(c) != 0 {
		t.Fatalf("a clash-free layout exists, got %d clashes: %v (placement %v)", len(c), c, got)
	}
}

func TestSuggestPicksTheCheapestOverlapWhenSlotsRunOut(t *testing.T) {
	// A triangle with two slots: one pair must share. a–b and a–c are hard
	// clashes, b–c is only a soft overlap, so b and c share.
	sessions := []rawBreakoutSession{
		sugSession("a", "", "u1:m", "u2:m"),
		sugSession("b", "", "u1:m", "u3:w"),
		sugSession("c", "", "u2:m", "u3:c"),
	}
	got := suggestBreakoutPlacement(sessions, []string{"s1", "s2"}, false)
	if got["b"] != got["c"] || got["a"] == got["b"] {
		t.Fatalf("want b and c together and a alone, got %v", got)
	}
}

func TestSuggestSpreadsUnlinkedSessions(t *testing.T) {
	var sessions []rawBreakoutSession
	for i := 0; i < 6; i++ {
		sessions = append(sessions, sugSession(fmt.Sprintf("s%d", i), "", fmt.Sprintf("u%d:m", i)))
	}
	got := suggestBreakoutPlacement(sessions, []string{"a", "b", "c"}, false)
	load := map[string]int{}
	for _, slot := range got {
		load[slot]++
	}
	if load["a"] != 2 || load["b"] != 2 || load["c"] != 2 {
		t.Fatalf("sessions with no shared people spread evenly, got %v", load)
	}
}

func TestSuggestKeepPlaced(t *testing.T) {
	sessions := []rawBreakoutSession{
		sugSession("a", "s2", "u1:m"),
		sugSession("b", "", "u1:m"),
		sugSession("c", "gone", "u9:m"), // its slot no longer exists: treated as unplaced
	}
	got := suggestBreakoutPlacement(sessions, []string{"s1", "s2"}, true)
	if got["a"] != "s2" {
		t.Errorf("a placed session must stay with keepPlaced, got %q", got["a"])
	}
	if got["b"] != "s1" {
		t.Errorf("b must avoid the slot of a, got %q", got["b"])
	}
	if got["c"] == "" || got["c"] == "gone" {
		t.Errorf("a session in a deleted slot must be placed anew, got %q", got["c"])
	}

	// Without keepPlaced the old slots are only a starting point.
	fresh := suggestBreakoutPlacement([]rawBreakoutSession{
		sugSession("a", "s1", "u1:m"),
		sugSession("b", "s1", "u1:m"),
	}, []string{"s1", "s2"}, false)
	if fresh["a"] == fresh["b"] {
		t.Errorf("a full redo must split the clash, got %v", fresh)
	}
}

func TestSuggestIgnoresUnapprovedAndHandlesEmptyInput(t *testing.T) {
	rejected := sugSession("r", "", "u1:m")
	rejected.Status = breakoutStatusRejected
	got := suggestBreakoutPlacement([]rawBreakoutSession{rejected, sugSession("a", "", "u1:m")}, []string{"s1"}, false)
	if _, ok := got["r"]; ok || got["a"] != "s1" {
		t.Errorf("only approved sessions are placed, got %v", got)
	}
	if got := suggestBreakoutPlacement(nil, []string{"s1"}, false); len(got) != 0 {
		t.Errorf("no sessions, no placement: %v", got)
	}
	if got := suggestBreakoutPlacement([]rawBreakoutSession{sugSession("a", "", "u1:m")}, nil, false); len(got) != 0 {
		t.Errorf("no slots, no placement: %v", got)
	}
}

func TestSuggestIsDeterministicAndNeverWorseThanTheStart(t *testing.T) {
	// A denser case: 8 sessions, 3 slots, people shared at mixed strengths.
	sessions := []rawBreakoutSession{
		sugSession("a", "s1", "u1:m", "u2:m", "u3:w"),
		sugSession("b", "s1", "u1:m", "u4:w", "u5:c"),
		sugSession("c", "s1", "u2:m", "u4:m", "u6:w"),
		sugSession("d", "s1", "u3:m", "u5:m", "u6:c"),
		sugSession("e", "s2", "u1:w", "u6:m", "u7:m"),
		sugSession("f", "s2", "u7:m", "u8:m", "u2:c"),
		sugSession("g", "s3", "u8:m", "u3:w", "u4:c"),
		sugSession("h", "s3", "u5:w", "u7:w", "u8:w"),
	}
	slots := []string{"s1", "s2", "s3"}
	first := suggestBreakoutPlacement(sessions, slots, false)
	for i := 0; i < 5; i++ {
		if again := suggestBreakoutPlacement(sessions, slots, false); !reflect.DeepEqual(first, again) {
			t.Fatalf("same input must give the same layout:\n%v\n%v", first, again)
		}
	}
	before := len(breakoutConflicts(sessions))
	after := len(breakoutConflicts(sugApply(sessions, first)))
	if before == 0 {
		t.Fatal("test setup: the starting layout should have clashes")
	}
	if after >= before {
		t.Fatalf("the suggestion must lower the clashes: before %d, after %d (%v)", before, after, first)
	}
}

// The endpoint: organizers only, needs slots, writes the draft, clears clashes.
func TestBreakoutSuggestScheduleHandler(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "One", "")
	bob, _ := a.Store.findOrCreateUser(ctx, "bob@oglimmer.com", "Bob", "Jones", "")
	carol, _ := a.Store.findOrCreateUser(ctx, "carol@oglimmer.com", "Carol", "Smith", "")
	mkEventForTest(t, a, ctx, admin.ID, "offsite", "2099-10-12", "2099-10-16")
	slug := []string{"slug", "offsite"}

	boWantStatus(t, "attendee runs the suggestion",
		boCall(t, a.handleSuggestBreakoutSchedule, bob, http.MethodPost, "", slug...), http.StatusForbidden)
	boWantStatus(t, "no slots yet",
		boCall(t, a.handleSuggestBreakoutSchedule, admin, http.MethodPost, "", slug...), http.StatusConflict)

	// Bob drives two sessions, Carol drives a third and is needed in Bob's first.
	mk := func(title, driver, needed string) {
		body := `{"title":"` + title + `","driverIds":["` + driver + `"]`
		if needed != "" {
			body += `,"neededIds":["` + needed + `"]`
		}
		boState(t, a.handleCreateBreakoutSession, admin, http.MethodPost, body+"}", slug...)
	}
	mk("One", bob.ID, carol.ID)
	mk("Two", bob.ID, "")
	mk("Three", carol.ID, "")
	st := boState(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
		`{"title":"Proposed only","driverIds":["`+bob.ID+`"]}`, slug...)
	boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"proposed"}`,
		"slug", "offsite", "sessionId", boSession(t, st, "Proposed only").ID)
	boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{"date":"2099-10-13","startTime":"10:00","endTime":"11:00"}`, slug...)
	st = boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{"date":"2099-10-13","startTime":"11:00","endTime":"12:00"}`, slug...)
	first := st.Slots[0].ID

	// Start from the worst layout: everything in the first slot.
	for _, title := range []string{"One", "Two", "Three"} {
		st = boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+first+`"}`,
			"slug", "offsite", "sessionId", boSession(t, st, title).ID)
	}
	if len(st.Conflicts) != 2 {
		t.Fatalf("setup: want bob and carol clashing, got %+v", st.Conflicts)
	}

	// keepPlaced: nothing is unplaced, so nothing moves and the clashes stay.
	st = boState(t, a.handleSuggestBreakoutSchedule, admin, http.MethodPost, `{"keepPlaced":true}`, slug...)
	if len(st.Conflicts) != 2 {
		t.Fatalf("keepPlaced must not move placed sessions, got %+v", st.Conflicts)
	}

	// Full redo: One alone, Two and Three together.
	st = boState(t, a.handleSuggestBreakoutSchedule, admin, http.MethodPost, "", slug...)
	if len(st.Conflicts) != 0 {
		t.Fatalf("the suggestion must clear the clashes, got %+v", st.Conflicts)
	}
	one, two, three := boSession(t, st, "One"), boSession(t, st, "Two"), boSession(t, st, "Three")
	if one.SlotID == nil || two.SlotID == nil || three.SlotID == nil {
		t.Fatal("every approved session must be placed")
	}
	if *two.SlotID != *three.SlotID || *one.SlotID == *two.SlotID {
		t.Fatalf("want One alone and Two+Three together, got %s %s %s", *one.SlotID, *two.SlotID, *three.SlotID)
	}
	if boSession(t, st, "Proposed only").SlotID != nil {
		t.Fatal("a session that is not approved must stay off the schedule")
	}
}
