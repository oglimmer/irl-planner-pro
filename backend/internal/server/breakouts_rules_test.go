package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The tests here cover the breakout rules around the main flow
// (breakouts_test.go): event scoping, the past-event lock, request validation,
// unknown / archived people, slot edits, and the route wiring.

const boUnknownUUID = "11111111-1111-1111-1111-111111111111"

// boSetup creates an admin, two attendees and the event "offsite" in the given
// phase, and returns the three users.
func boSetup(t *testing.T, a *App, phase string) (admin, bob, carol *User) {
	t.Helper()
	ctx := context.Background()
	admin, _ = a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "One", "")
	bob, _ = a.Store.findOrCreateUser(ctx, "bob@oglimmer.com", "Bob", "Jones", "")
	carol, _ = a.Store.findOrCreateUser(ctx, "carol@oglimmer.com", "Carol", "Smith", "")
	mkEventForTest(t, a, ctx, admin.ID, "offsite", "2099-10-12", "2099-10-16")
	if phase != breakoutPhaseOff {
		boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"`+phase+`"}`, "slug", "offsite")
	}
	return admin, bob, carol
}

// boAddSession adds an approved session (as the admin) and returns its id.
func boAddSession(t *testing.T, a *App, admin *User, slug, title, access, driverID string) string {
	t.Helper()
	st := boState(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
		`{"title":"`+title+`","access":"`+access+`","driverIds":["`+driverID+`"]}`, "slug", slug)
	return boSession(t, st, title).ID
}

func TestBreakoutSlotUpdate(t *testing.T) {
	a := testDBApp(t)
	admin, bob, _ := boSetup(t, a, breakoutPhaseScheduling)
	st := boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost,
		`{"date":"2099-10-13","startTime":"10:00","endTime":"11:00","label":"Old"}`, "slug", "offsite")
	slot := st.Slots[0].ID
	sess := boAddSession(t, a, admin, "offsite", "Topic", "open", admin.ID)
	boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+slot+`"}`, "slug", "offsite", "sessionId", sess)

	// A changed slot keeps its id, so the sessions placed in it stay placed.
	st = boState(t, a.handleUpdateBreakoutSlot, admin, http.MethodPut,
		`{"date":"2099-10-14","startTime":"15:30","endTime":"16:15","label":" New "}`, "slug", "offsite", "slotId", slot)
	if len(st.Slots) != 1 {
		t.Fatalf("want 1 slot, got %+v", st.Slots)
	}
	got := st.Slots[0]
	if got.ID != slot || got.Date != "2099-10-14" || got.StartTime != "15:30" || got.EndTime != "16:15" || got.Label != "New" {
		t.Fatalf("slot not updated: %+v", got)
	}
	if s := boSession(t, st, "Topic"); s.SlotID == nil || *s.SlotID != slot {
		t.Fatal("a session must stay in a slot that is edited")
	}

	update := func(u *User, body, slotID string) *httptest.ResponseRecorder {
		return boCall(t, a.handleUpdateBreakoutSlot, u, http.MethodPut, body, "slug", "offsite", "slotId", slotID)
	}
	ok := `{"date":"2099-10-14","startTime":"09:00","endTime":"10:00"}`
	boWantStatus(t, "attendee edits a slot", update(bob, ok, slot), http.StatusForbidden)
	boWantStatus(t, "end before start", update(admin, `{"date":"2099-10-14","startTime":"11:00","endTime":"10:00"}`, slot), http.StatusBadRequest)
	boWantStatus(t, "day outside the event", update(admin, `{"date":"2099-12-01","startTime":"09:00","endTime":"10:00"}`, slot), http.StatusBadRequest)
	boWantStatus(t, "unknown slot", update(admin, ok, boUnknownUUID), http.StatusNotFound)
	boWantStatus(t, "malformed slot id", update(admin, ok, "nope"), http.StatusNotFound)
	boWantStatus(t, "invalid json", update(admin, `{`, slot), http.StatusBadRequest)
}

// A session or slot id is only valid together with its own event's slug.
func TestBreakoutEventScoping(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, bob, _ := boSetup(t, a, breakoutPhaseInterest)
	mkEventForTest(t, a, ctx, admin.ID, "other", "2099-11-12", "2099-11-16")
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"interest"}`, "slug", "other")

	sess := boAddSession(t, a, admin, "offsite", "Topic", "open", admin.ID)
	st := boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost,
		`{"date":"2099-11-13","startTime":"10:00","endTime":"11:00"}`, "slug", "other")
	otherSlot := st.Slots[0].ID

	// The session of "offsite" does not exist under "other".
	onOther := func(h http.HandlerFunc, u *User, body string, extra ...string) *httptest.ResponseRecorder {
		return boCall(t, h, u, http.MethodPut, body, append([]string{"slug", "other", "sessionId", sess}, extra...)...)
	}
	title := `{"title":"Hijack","driverIds":["` + admin.ID + `"]}`
	boWantStatus(t, "edit via another event", onOther(a.handleUpdateBreakoutSession, admin, title), http.StatusNotFound)
	boWantStatus(t, "status via another event", onOther(a.handleSetBreakoutSessionStatus, admin, `{"status":"rejected"}`), http.StatusNotFound)
	boWantStatus(t, "slot via another event", onOther(a.handleSetBreakoutSessionSlot, admin, `{"slotId":null}`), http.StatusNotFound)
	boWantStatus(t, "interest via another event", onOther(a.handleSetBreakoutInterest, bob, `{"interest":"must"}`), http.StatusNotFound)
	boWantStatus(t, "person via another event", onOther(a.handleSetBreakoutPerson, admin, `{"decision":"approved"}`, "userId", bob.ID), http.StatusNotFound)
	boWantStatus(t, "malformed session id",
		boCall(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{"interest":"must"}`, "slug", "offsite", "sessionId", "nope"), http.StatusNotFound)
	boWantStatus(t, "unknown session id",
		boCall(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{"interest":"must"}`, "slug", "offsite", "sessionId", boUnknownUUID), http.StatusNotFound)

	// A slot of "other" cannot hold a session of "offsite", and cannot be
	// changed or removed through "offsite".
	boWantStatus(t, "place into another event's slot",
		boCall(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+otherSlot+`"}`, "slug", "offsite", "sessionId", sess), http.StatusBadRequest)
	boWantStatus(t, "edit another event's slot",
		boCall(t, a.handleUpdateBreakoutSlot, admin, http.MethodPut,
			`{"date":"2099-10-13","startTime":"09:00","endTime":"10:00"}`, "slug", "offsite", "slotId", otherSlot), http.StatusNotFound)
	boState(t, a.handleDeleteBreakoutSlot, admin, http.MethodDelete, "", "slug", "offsite", "slotId", otherSlot)
	var n int
	if err := a.DB.QueryRowContext(ctx, `SELECT count(*) FROM breakout_slots WHERE id = $1`, otherSlot).Scan(&n); err != nil || n != 1 {
		t.Fatalf("a slot must not be deletable through another event (count %d, err %v)", n, err)
	}

	// Nothing above changed the session.
	st = boState(t, a.handleGetBreakouts, admin, http.MethodGet, "", "slug", "offsite")
	if s := boSession(t, st, "Topic"); s.Status != "approved" || s.SlotID != nil || len(s.People) != 1 {
		t.Fatalf("the session was changed through another event: %+v", s)
	}
}

// Once the event is over, only organizers can still write.
func TestBreakoutPastEventLocksAttendees(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "One", "")
	bob, _ := a.Store.findOrCreateUser(ctx, "bob@oglimmer.com", "Bob", "Jones", "")
	mkEventForTest(t, a, ctx, admin.ID, "old", "2000-10-12", "2000-10-16")
	slug := []string{"slug", "old"}

	st := boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"proposals"}`, slug...)
	if !st.IsPast {
		t.Fatal("test setup: the event should be past")
	}
	st = boState(t, a.handleGetBreakouts, bob, http.MethodGet, "", slug...)
	if st.CanPropose {
		t.Error("an attendee cannot propose for a past event")
	}
	boWantStatus(t, "propose for a past event",
		boCall(t, a.handleCreateBreakoutSession, bob, http.MethodPost, `{"title":"Late","driverIds":["`+bob.ID+`"]}`, slug...), http.StatusForbidden)

	// The organizer still can, in any phase.
	sess := boAddSession(t, a, admin, "old", "Wrap-up", "open", admin.ID)
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"interest"}`, slug...)
	boWantStatus(t, "interest for a past event",
		boCall(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{"interest":"must"}`, "slug", "old", "sessionId", sess), http.StatusForbidden)
	st = boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":"approved"}`, "slug", "old", "sessionId", sess, "userId", bob.ID)
	if got := boSession(t, st, "Wrap-up"); len(got.Attendees) != 2 {
		t.Fatalf("an organizer can still put people in after the event, got %+v", got.Attendees)
	}
}

func TestBreakoutRequestValidation(t *testing.T) {
	a := testDBApp(t)
	admin, bob, carol := boSetup(t, a, breakoutPhaseScheduling)
	slug := []string{"slug", "offsite"}
	sess := boAddSession(t, a, admin, "offsite", "Topic", "approval", admin.ID)
	on := func(kv ...string) []string { return append([]string{"slug", "offsite", "sessionId", sess}, kv...) }

	// Settings.
	boWantStatus(t, "unknown phase",
		boCall(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"party"}`, slug...), http.StatusBadRequest)
	boWantStatus(t, "settings invalid json",
		boCall(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `nope`, slug...), http.StatusBadRequest)
	st := boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"openProposals":false}`, slug...)
	if st.Phase != breakoutPhaseScheduling || st.OpenProposals {
		t.Fatalf("a settings call without a phase keeps the phase: %+v", st)
	}

	// Status and slot.
	boWantStatus(t, "unknown status",
		boCall(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"maybe"}`, on()...), http.StatusBadRequest)
	st = boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{"date":"2099-10-13","startTime":"10:00","endTime":"11:00"}`, slug...)
	slot := st.Slots[0].ID
	boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"proposed"}`, on()...)
	boWantStatus(t, "place a session that is not approved",
		boCall(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+slot+`"}`, on()...), http.StatusConflict)
	boWantStatus(t, "interest in a session that is not approved (wrong phase comes first)",
		boCall(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{"interest":"must"}`, on()...), http.StatusForbidden)
	boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"approved"}`, on()...)
	boWantStatus(t, "malformed slot id",
		boCall(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"nope"}`, on()...), http.StatusBadRequest)
	boWantStatus(t, "unknown slot id",
		boCall(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+boUnknownUUID+`"}`, on()...), http.StatusBadRequest)
	// "" and null both mean "not scheduled".
	boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+slot+`"}`, on()...)
	st = boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":""}`, on()...)
	if boSession(t, st, "Topic").SlotID != nil {
		t.Fatal("an empty slot id must take the session off the schedule")
	}

	// The organizer's call on one person.
	person := func(body, userID string) *httptest.ResponseRecorder {
		return boCall(t, a.handleSetBreakoutPerson, admin, http.MethodPut, body, on("userId", userID)...)
	}
	boWantStatus(t, "unknown decision", person(`{"decision":"maybe"}`, bob.ID), http.StatusBadRequest)
	boWantStatus(t, "unknown interest", person(`{"interest":"maybe"}`, bob.ID), http.StatusBadRequest)
	boWantStatus(t, "unknown person", person(`{"decision":"approved"}`, boUnknownUUID), http.StatusNotFound)
	boWantStatus(t, "malformed person id", person(`{"decision":"approved"}`, "nope"), http.StatusNotFound)
	boWantStatus(t, "person invalid json", person(`{`, bob.ID), http.StatusBadRequest)

	// An organizer can record somebody's interest for them; in an approval
	// session it waits for a decision like any other request, and a later
	// decision does not wipe the interest.
	st = boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"interest":"want"}`, on("userId", carol.ID)...)
	find := func(st BreakoutState, id string) *BreakoutPerson {
		for _, p := range boSession(t, st, "Topic").People {
			if p.ID == id {
				return &p
			}
		}
		return nil
	}
	if p := find(st, carol.ID); p == nil || p.Interest != "want" || p.Attendance != "pending" {
		t.Fatalf("interest set by the organizer is wrong: %+v", p)
	}
	st = boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":"approved"}`, on("userId", carol.ID)...)
	if p := find(st, carol.ID); p == nil || p.Interest != "want" || p.Decision != "approved" || p.Attendance != "yes" {
		t.Fatalf("a decision must keep the interest: %+v", p)
	}
	// Clearing both removes the person from the session again.
	st = boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":"","interest":""}`, on("userId", carol.ID)...)
	if p := find(st, carol.ID); p != nil {
		t.Fatalf("an empty relation must be removed, got %+v", p)
	}

	// Sessions: invalid json, and the phase gate for a normal attendee.
	boWantStatus(t, "session invalid json",
		boCall(t, a.handleCreateBreakoutSession, admin, http.MethodPost, `{`, slug...), http.StatusBadRequest)
	boWantStatus(t, "attendee adds a session outside the topics step",
		boCall(t, a.handleCreateBreakoutSession, bob, http.MethodPost, `{"title":"T","driverIds":["`+bob.ID+`"]}`, slug...), http.StatusForbidden)
}

// Only organizers propose when the topics step is closed to everybody else.
func TestBreakoutOrganizersOnlyProposals(t *testing.T) {
	a := testDBApp(t)
	admin, bob, _ := boSetup(t, a, breakoutPhaseProposals)
	slug := []string{"slug", "offsite"}
	body := `{"title":"Idea","driverIds":["` + bob.ID + `"]}`

	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"openProposals":false}`, slug...)
	if st := boState(t, a.handleGetBreakouts, bob, http.MethodGet, "", slug...); st.CanPropose {
		t.Error("canPropose must be false for an attendee when proposals are organizers-only")
	}
	boWantStatus(t, "attendee proposes in organizers-only mode",
		boCall(t, a.handleCreateBreakoutSession, bob, http.MethodPost, body, slug...), http.StatusForbidden)

	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"openProposals":true}`, slug...)
	st := boState(t, a.handleCreateBreakoutSession, bob, http.MethodPost, body, slug...)
	idea := boSession(t, st, "Idea")

	// The proposer reworks the topic until the organizers rule on it.
	edit := `{"title":"Better idea","access":"approval","driverIds":["` + bob.ID + `"]}`
	st = boState(t, a.handleUpdateBreakoutSession, bob, http.MethodPut, edit, "slug", "offsite", "sessionId", idea.ID)
	if got := boSession(t, st, "Better idea"); got.Access != "approval" || got.Status != "proposed" {
		t.Fatalf("own proposal not updated: %+v", got)
	}
	boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"approved"}`, "slug", "offsite", "sessionId", idea.ID)
	boWantStatus(t, "proposer edits after the review",
		boCall(t, a.handleUpdateBreakoutSession, bob, http.MethodPut, edit, "slug", "offsite", "sessionId", idea.ID), http.StatusForbidden)
}

func TestBreakoutUnknownAndArchivedPeople(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, bob, carol := boSetup(t, a, breakoutPhaseProposals)
	slug := []string{"slug", "offsite"}
	count := func() int {
		var n int
		if err := a.DB.QueryRowContext(ctx, `SELECT count(*) FROM breakout_sessions`).Scan(&n); err != nil {
			t.Fatalf("count sessions: %v", err)
		}
		return n
	}

	// A well-formed id that is nobody: refused, and nothing is left behind.
	boWantStatus(t, "unknown driver",
		boCall(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
			`{"title":"Ghost","driverIds":["`+boUnknownUUID+`"]}`, slug...), http.StatusBadRequest)
	boWantStatus(t, "unknown needed person",
		boCall(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
			`{"title":"Ghost","driverIds":["`+admin.ID+`"],"neededIds":["`+boUnknownUUID+`"]}`, slug...), http.StatusBadRequest)
	if n := count(); n != 0 {
		t.Fatalf("a refused session must be rolled back, found %d", n)
	}

	st := boState(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
		`{"title":"Topic","driverIds":["`+bob.ID+`"],"neededIds":["`+carol.ID+`"]}`, slug...)
	topic := boSession(t, st, "Topic")
	if len(st.People) != 3 || len(topic.Needed) != 1 {
		t.Fatalf("setup: want 3 people in the picker and carol needed, got %d / %+v", len(st.People), topic.Needed)
	}
	// The same refusal on an edit keeps the session as it was.
	boWantStatus(t, "unknown driver on edit",
		boCall(t, a.handleUpdateBreakoutSession, admin, http.MethodPut,
			`{"title":"Changed","driverIds":["`+boUnknownUUID+`"]}`, "slug", "offsite", "sessionId", topic.ID), http.StatusBadRequest)
	st = boState(t, a.handleGetBreakouts, admin, http.MethodGet, "", slug...)
	if got := boSession(t, st, "Topic"); len(got.Drivers) != 1 || got.Drivers[0].ID != bob.ID {
		t.Fatalf("a refused edit must change nothing: %+v", got)
	}

	// An archived person leaves the picker and every session, and cannot be
	// named again.
	if _, err := a.DB.ExecContext(ctx, `UPDATE users SET archived = true WHERE id = $1`, carol.ID); err != nil {
		t.Fatalf("archive carol: %v", err)
	}
	st = boState(t, a.handleGetBreakouts, admin, http.MethodGet, "", slug...)
	for _, p := range st.People {
		if p.ID == carol.ID {
			t.Error("an archived person must not be in the picker")
		}
	}
	if got := boSession(t, st, "Topic"); len(got.Needed) != 0 || len(got.People) != 1 {
		t.Errorf("an archived person must not show on a session: needed=%+v people=%+v", got.Needed, got.People)
	}
	boWantStatus(t, "archived driver",
		boCall(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
			`{"title":"Late","driverIds":["`+carol.ID+`"]}`, slug...), http.StatusBadRequest)
	boWantStatus(t, "archived organizer",
		boCall(t, a.handleSaveBreakoutOrganizers, admin, http.MethodPut, `{"userIds":["`+carol.ID+`"]}`, slug...), http.StatusBadRequest)
}

// The event read carries the phase (the attendee page uses it for its link).
func TestEventCarriesBreakoutPhase(t *testing.T) {
	a := testDBApp(t)
	admin, _, _ := boSetup(t, a, breakoutPhaseOff)
	ctx := context.Background()
	e, err := a.Store.loadEventByColumn(ctx, "slug", "offsite", time.Now())
	if err != nil || e.BreakoutPhase != breakoutPhaseOff {
		t.Fatalf("a new event starts with breakouts off, got %q (err %v)", e.BreakoutPhase, err)
	}
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"interest"}`, "slug", "offsite")
	e, err = a.Store.loadEventByColumn(ctx, "slug", "offsite", time.Now())
	if err != nil || e.BreakoutPhase != breakoutPhaseInterest {
		t.Fatalf("the event must carry the new phase, got %q (err %v)", e.BreakoutPhase, err)
	}
}

// Every breakout route is wired, sits behind the login, and — for a signed-in
// attendee — the organizer routes answer 403.
func TestBreakoutRoutes(t *testing.T) {
	a := testDBApp(t)
	admin, bob, _ := boSetup(t, a, breakoutPhaseScheduling)
	sess := boAddSession(t, a, admin, "offsite", "Topic", "open", admin.ID)
	st := boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost,
		`{"date":"2099-10-13","startTime":"10:00","endTime":"11:00"}`, "slug", "offsite")
	slot := st.Slots[0].ID
	router := NewRouter(a)
	base := "/api/events/offsite/breakouts"

	do := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	bobToken, err := a.issueToken(bob.ID, bob.TokenVersion)
	if err != nil {
		t.Fatalf("token: %v", err)
	}
	adminToken, _ := a.issueToken(admin.ID, admin.TokenVersion)

	routes := []struct {
		method, path, body string
		organizerOnly      bool
	}{
		{http.MethodGet, base, "", false},
		{http.MethodPut, base + "/settings", `{"phase":"scheduling"}`, true},
		{http.MethodPut, base + "/organizers", `{"userIds":[]}`, true},
		{http.MethodPost, base + "/sessions", `{"title":"X","driverIds":["` + admin.ID + `"]}`, true}, // attendee: wrong phase
		{http.MethodPut, base + "/sessions/" + sess, `{"title":"Topic","driverIds":["` + admin.ID + `"]}`, true},
		{http.MethodPut, base + "/sessions/" + sess + "/status", `{"status":"approved"}`, true},
		{http.MethodPut, base + "/sessions/" + sess + "/slot", `{"slotId":null}`, true},
		{http.MethodPut, base + "/sessions/" + sess + "/interest", `{"interest":"want"}`, true}, // attendee: wrong phase
		{http.MethodPut, base + "/sessions/" + sess + "/people/" + bob.ID, `{"decision":"approved"}`, true},
		{http.MethodPost, base + "/slots", `{"date":"2099-10-13","startTime":"12:00","endTime":"13:00"}`, true},
		{http.MethodPut, base + "/slots/" + slot, `{"date":"2099-10-13","startTime":"10:00","endTime":"11:30"}`, true},
		{http.MethodPost, base + "/schedule/suggest", `{}`, true},
		{http.MethodDelete, base + "/slots/" + slot, "", true},
	}
	for _, rt := range routes {
		name := rt.method + " " + strings.TrimPrefix(rt.path, base)
		if w := do(rt.method, rt.path, rt.body, ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a login: status %d, want 401", name, w.Code)
		}
		want := http.StatusOK
		if rt.organizerOnly {
			want = http.StatusForbidden
		}
		if w := do(rt.method, rt.path, rt.body, bobToken); w.Code != want {
			t.Errorf("%s as an attendee: status %d, want %d (%s)", name, w.Code, want, w.Body.String())
		}
	}
	// The same calls reach their handlers for an admin. The slot delete runs
	// last, so the calls before it still find the slot. Stating an interest is
	// the one call the phase gates for everybody, organizers included.
	for _, rt := range routes {
		name := rt.method + " " + strings.TrimPrefix(rt.path, base)
		want := http.StatusOK
		if strings.HasSuffix(rt.path, "/interest") {
			want = http.StatusForbidden
		}
		if w := do(rt.method, rt.path, rt.body, adminToken); w.Code != want {
			t.Errorf("%s as an admin: status %d, want %d (%s)", name, w.Code, want, w.Body.String())
		}
	}
}

// The size limits and small fallbacks of the pure helpers.
func TestBreakoutLimitsAndFallbacks(t *testing.T) {
	const id = "22222222-2222-2222-2222-222222222222"

	long := breakoutSessionReq{Title: "T", Description: strings.Repeat("x", breakoutMaxDescription+1), DriverIDs: []string{id}}
	if _, err := long.normalize(); err == nil {
		t.Error("a description over the limit must be refused")
	}
	crowd := breakoutSessionReq{Title: "T", DriverIDs: []string{id}}
	for i := 0; i < breakoutMaxPeople; i++ {
		crowd.SuggestedIDs = append(crowd.SuggestedIDs, fmt.Sprintf("3000%04d-2222-2222-2222-222222222222", i))
	}
	if _, err := crowd.normalize(); err == nil {
		t.Error("more people than the limit must be refused")
	}

	start := time.Date(2099, 10, 12, 0, 0, 0, 0, time.UTC)
	slot := breakoutSlotReq{Date: "2099-10-12", StartTime: "09:00", EndTime: "10:00", Label: strings.Repeat("x", breakoutMaxLabel+1)}
	if _, err := slot.normalize(start, start); err == nil {
		t.Error("a label over the limit must be refused")
	}

	if got := newPersonRef("1", "", " ", "nameless@oglimmer.com").Name; got != "nameless@oglimmer.com" {
		t.Errorf("a person with no name shows as their email, got %q", got)
	}
	if got := newPersonRef("1", "Ada", "", "a@oglimmer.com").Name; got != "Ada" {
		t.Errorf("a first name alone is the display name, got %q", got)
	}

	// Phase "off" hides everything from a non-organizer, their own topic too.
	me := PersonRef{ID: "me"}
	raw := rawBreakoutSession{ID: "s", Status: breakoutStatusApproved, ProposedBy: &me,
		People: []BreakoutPerson{{PersonRef: PersonRef{ID: "x"}, Interest: breakoutInterestCurious, Attendance: breakoutAttendYes}}}
	if _, ok := buildBreakoutSession(raw, breakoutViewer{UserID: "me", Phase: breakoutPhaseOff}); ok {
		t.Error("nothing is visible to a non-organizer while planning is off")
	}
	s, ok := buildBreakoutSession(raw, breakoutViewer{UserID: "me", Phase: breakoutPhaseInterest})
	if !ok || s.Counts.Curious != 1 || s.Counts.Must != 0 {
		t.Errorf("curious answers are counted: %+v (visible %v)", s.Counts, ok)
	}
}

// Small refusals the main flow does not walk through.
func TestBreakoutSmallRefusals(t *testing.T) {
	a := testDBApp(t)
	admin, bob, _ := boSetup(t, a, breakoutPhaseInterest)
	slug := []string{"slug", "offsite"}

	// Interest needs an approved session, also in the interest step.
	sess := boAddSession(t, a, admin, "offsite", "Topic", "open", admin.ID)
	boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"proposed"}`, "slug", "offsite", "sessionId", sess)
	boWantStatus(t, "interest in a session that is not approved",
		boCall(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{"interest":"must"}`, "slug", "offsite", "sessionId", sess), http.StatusConflict)
	boWantStatus(t, "interest invalid json",
		boCall(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{`, "slug", "offsite", "sessionId", sess), http.StatusBadRequest)

	boWantStatus(t, "malformed organizer id",
		boCall(t, a.handleSaveBreakoutOrganizers, admin, http.MethodPut, `{"userIds":["nope"]}`, slug...), http.StatusBadRequest)
	boWantStatus(t, "organizers invalid json",
		boCall(t, a.handleSaveBreakoutOrganizers, admin, http.MethodPut, `{`, slug...), http.StatusBadRequest)
	// The same person twice is one organizer.
	st := boState(t, a.handleSaveBreakoutOrganizers, admin, http.MethodPut, `{"userIds":["`+bob.ID+`","`+bob.ID+`"]}`, slug...)
	if len(st.Organizers) != 1 {
		t.Fatalf("a repeated id is one organizer, got %+v", st.Organizers)
	}

	for name, call := range map[string]*httptest.ResponseRecorder{
		"status invalid json":       boCall(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{`, "slug", "offsite", "sessionId", sess),
		"session slot invalid json": boCall(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{`, "slug", "offsite", "sessionId", sess),
		"new slot invalid json":     boCall(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{`, slug...),
		"edit invalid json":         boCall(t, a.handleUpdateBreakoutSession, admin, http.MethodPut, `{`, "slug", "offsite", "sessionId", sess),
		"edit without a driver":     boCall(t, a.handleUpdateBreakoutSession, admin, http.MethodPut, `{"title":"T"}`, "slug", "offsite", "sessionId", sess),
		"suggest invalid json":      boCall(t, a.handleSuggestBreakoutSchedule, admin, http.MethodPost, `{`, slug...),
	} {
		boWantStatus(t, name, call, http.StatusBadRequest)
	}
}
