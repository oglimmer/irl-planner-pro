package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// --- pure rules ----------------------------------------------------------------

func TestBreakoutAttendance(t *testing.T) {
	cases := []struct {
		name                             string
		access, role, interest, decision string
		want                             string
	}{
		{"no relation", "open", "", "", "", "no"},
		{"open self invite", "open", "", "curious", "", "yes"},
		{"approval waits", "approval", "", "must", "", "pending"},
		{"approval approved", "approval", "", "want", "approved", "yes"},
		{"assigned ignores interest", "assigned", "", "must", "", "no"},
		{"assigned by organizer", "assigned", "", "", "approved", "yes"},
		{"driver is in", "assigned", "driver", "", "", "yes"},
		{"needed is in", "approval", "needed", "", "", "yes"},
		{"suggested alone is not in", "open", "suggested", "", "", "no"},
		{"decline beats role", "open", "driver", "must", "declined", "no"},
		{"decline beats open interest", "open", "", "must", "declined", "no"},
	}
	for _, c := range cases {
		if got := breakoutAttendance(c.access, c.role, c.interest, c.decision); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestBreakoutSessionVisible(t *testing.T) {
	cases := []struct {
		name   string
		v      breakoutViewer
		status string
		isMine bool
		want   bool
	}{
		{"organizer sees a rejected one", breakoutViewer{IsOrganizer: true, Phase: "off"}, "rejected", false, true},
		{"nobody else sees anything while off", breakoutViewer{Phase: "off"}, "approved", true, false},
		{"open proposal while collecting", breakoutViewer{Phase: "proposals"}, "proposed", false, true},
		{"open proposal while in review", breakoutViewer{Phase: "review"}, "proposed", false, true},
		{"unapproved hidden once interest opens", breakoutViewer{Phase: "interest"}, "proposed", false, false},
		{"rejected hidden from others", breakoutViewer{Phase: "review"}, "rejected", false, false},
		{"own rejected stays visible", breakoutViewer{Phase: "interest"}, "rejected", true, true},
		{"approved is visible", breakoutViewer{Phase: "published"}, "approved", false, true},
	}
	for _, c := range cases {
		if got := breakoutSessionVisible(c.v, c.status, c.isMine); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestBreakoutWriteRules(t *testing.T) {
	anyone := breakoutViewer{Phase: "proposals"}
	if !canProposeBreakout(anyone, true) {
		t.Error("everybody may propose in an open proposals phase")
	}
	if canProposeBreakout(anyone, false) {
		t.Error("only organizers may propose when proposals are closed to others")
	}
	if canProposeBreakout(breakoutViewer{Phase: "review"}, true) {
		t.Error("proposals close when the review starts")
	}
	if canProposeBreakout(breakoutViewer{Phase: "proposals", IsPast: true}, true) {
		t.Error("a past event takes no proposals")
	}
	if !canProposeBreakout(breakoutViewer{Phase: "off", IsOrganizer: true}, false) {
		t.Error("organizers may always add a session")
	}

	if !canEditBreakoutSession(anyone, "proposed", true) {
		t.Error("a proposer may rework an undecided topic")
	}
	if canEditBreakoutSession(anyone, "approved", true) {
		t.Error("a proposer may not change a topic the organizers ruled on")
	}
	if canEditBreakoutSession(anyone, "proposed", false) {
		t.Error("nobody edits a colleague's topic")
	}
	if !canEditBreakoutSession(breakoutViewer{Phase: "published", IsOrganizer: true}, "rejected", false) {
		t.Error("organizers may edit everything")
	}
}

func TestBuildBreakoutSessionHidesDraftDetail(t *testing.T) {
	alice := PersonRef{ID: "a", Name: "Alice"}
	raw := rawBreakoutSession{
		ID: "s1", Title: "Topic", Access: "open", Status: "approved", SlotID: "slot1",
		ProposedBy: &alice,
		People: []BreakoutPerson{
			{PersonRef: alice, Role: "driver", Attendance: "yes"},
			{PersonRef: PersonRef{ID: "b", Name: "Bob"}, Role: "suggested", Attendance: "no"},
			{PersonRef: PersonRef{ID: "c", Name: "Carol"}, Interest: "must", Attendance: "yes"},
		},
	}

	// Carol, a plain attendee, before the schedule is published.
	s, ok := buildBreakoutSession(raw, breakoutViewer{UserID: "c", Phase: "scheduling"})
	if !ok {
		t.Fatal("an approved session must be visible")
	}
	if s.SlotID != nil {
		t.Error("the slot is a draft until published")
	}
	if len(s.Attendees) != 0 || len(s.People) != 0 || len(s.Suggested) != 0 {
		t.Errorf("draft detail leaked: attendees=%d people=%d suggested=%d", len(s.Attendees), len(s.People), len(s.Suggested))
	}
	if s.MyInterest != "must" || s.MyAttendance != "yes" || s.Counts.Must != 1 {
		t.Errorf("own answer / counts wrong: %+v", s)
	}
	if len(s.Drivers) != 1 {
		t.Errorf("drivers are public, got %d", len(s.Drivers))
	}

	// Same viewer once published: slot and attendee list appear.
	s, _ = buildBreakoutSession(raw, breakoutViewer{UserID: "c", Phase: "published"})
	if s.SlotID == nil || *s.SlotID != "slot1" {
		t.Error("published schedule must show the slot")
	}
	if len(s.Attendees) != 2 {
		t.Errorf("want 2 attendees (driver + open interest), got %d", len(s.Attendees))
	}
	if len(s.People) != 0 {
		t.Error("the per-person detail stays organizer-only")
	}

	// The organizer sees everything, in any phase.
	s, _ = buildBreakoutSession(raw, breakoutViewer{UserID: "x", IsOrganizer: true, Phase: "review"})
	if s.SlotID == nil || len(s.People) != 3 || len(s.Suggested) != 1 || !s.CanEdit {
		t.Errorf("organizer view incomplete: %+v", s)
	}
}

func TestBreakoutConflicts(t *testing.T) {
	alice := PersonRef{ID: "a", Name: "Alice"}
	bob := PersonRef{ID: "b", Name: "Bob"}
	sessions := []rawBreakoutSession{
		{ID: "s1", Status: "approved", SlotID: "slot1", People: []BreakoutPerson{
			{PersonRef: alice, Role: "driver", Attendance: "yes"},
			{PersonRef: bob, Interest: "want", Attendance: "yes"},
		}},
		{ID: "s2", Status: "approved", SlotID: "slot1", People: []BreakoutPerson{
			{PersonRef: alice, Interest: "must", Attendance: "pending"},
			{PersonRef: bob, Interest: "curious", Attendance: "yes"},
		}},
		// Another slot, a rejected session and a declined person never clash.
		{ID: "s3", Status: "approved", SlotID: "slot2", People: []BreakoutPerson{
			{PersonRef: alice, Role: "needed", Attendance: "yes"},
		}},
		{ID: "s4", Status: "rejected", SlotID: "slot1", People: []BreakoutPerson{
			{PersonRef: alice, Role: "driver", Attendance: "yes"},
		}},
		{ID: "s5", Status: "approved", SlotID: "slot2", People: []BreakoutPerson{
			{PersonRef: alice, Interest: "must", Decision: "declined", Attendance: "no"},
		}},
		{ID: "s6", Status: "approved", SlotID: "", People: []BreakoutPerson{
			{PersonRef: alice, Role: "driver", Attendance: "yes"},
		}},
	}
	got := breakoutConflicts(sessions)
	if len(got) != 1 {
		t.Fatalf("want exactly 1 conflict, got %d: %+v", len(got), got)
	}
	c := got[0]
	if c.SlotID != "slot1" || c.Person.ID != "a" || strings.Join(c.SessionIDs, ",") != "s1,s2" {
		t.Errorf("wrong conflict: %+v", c)
	}
}

func TestBreakoutSessionReqNormalize(t *testing.T) {
	const a = "11111111-1111-1111-1111-111111111111"
	const b = "22222222-2222-2222-2222-222222222222"

	req := breakoutSessionReq{Title: "  Topic  ", DriverIDs: []string{a}, NeededIDs: []string{a, b}, SuggestedIDs: []string{b}}
	roles, err := req.normalize()
	if err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if req.Title != "Topic" || req.Access != "open" {
		t.Errorf("not normalised: title=%q access=%q", req.Title, req.Access)
	}
	if len(roles) != 2 || roles[0] != (breakoutRoleAssignment{a, "driver"}) || roles[1] != (breakoutRoleAssignment{b, "needed"}) {
		t.Errorf("a person keeps their strongest role only, got %+v", roles)
	}

	bad := []breakoutSessionReq{
		{Title: " ", DriverIDs: []string{a}},
		{Title: "T"},                         // no driver
		{Title: "T", NeededIDs: []string{a}}, // still no driver
		{Title: "T", DriverIDs: []string{"not-a-uuid"}},
		{Title: "T", DriverIDs: []string{a}, Access: "secret"},
		{Title: strings.Repeat("x", breakoutMaxTitle+1), DriverIDs: []string{a}},
	}
	for i, r := range bad {
		if _, err := r.normalize(); err == nil {
			t.Errorf("bad request %d was accepted", i)
		}
	}
}

func TestBreakoutSlotReqNormalize(t *testing.T) {
	start := time.Date(2099, 10, 12, 0, 0, 0, 0, time.UTC)
	end := time.Date(2099, 10, 16, 0, 0, 0, 0, time.UTC)

	ok := breakoutSlotReq{Date: "2099-10-13", StartTime: "09:30", EndTime: "10:15", Label: " Morning "}
	if _, err := ok.normalize(start, end); err != nil {
		t.Fatalf("valid slot rejected: %v", err)
	}
	if ok.Label != "Morning" {
		t.Errorf("label not trimmed: %q", ok.Label)
	}

	bad := []breakoutSlotReq{
		{Date: "2099-10-11", StartTime: "09:00", EndTime: "10:00"}, // before the event
		{Date: "2099-10-17", StartTime: "09:00", EndTime: "10:00"}, // after the event
		{Date: "13/10/2099", StartTime: "09:00", EndTime: "10:00"},
		{Date: "2099-10-13", StartTime: "9:00", EndTime: "10:00"},
		{Date: "2099-10-13", StartTime: "25:00", EndTime: "26:00"},
		{Date: "2099-10-13", StartTime: "10:00", EndTime: "10:00"},
		{Date: "2099-10-13", StartTime: "11:00", EndTime: "10:00"},
	}
	for i, r := range bad {
		if _, err := r.normalize(start, end); err == nil {
			t.Errorf("bad slot %d was accepted", i)
		}
	}
}

// --- DB-backed flow --------------------------------------------------------------

// boCall runs one breakout handler as the given user and returns the recorder.
func boCall(t *testing.T, h http.HandlerFunc, u *User, method, body string, params ...string) *httptest.ResponseRecorder {
	t.Helper()
	ctx := context.WithValue(context.Background(), ctxUserKey, u)
	ctx = withParams(ctx, params...)
	r := httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

// boState runs a handler that must succeed and decodes the returned state.
func boState(t *testing.T, h http.HandlerFunc, u *User, method, body string, params ...string) BreakoutState {
	t.Helper()
	w := boCall(t, h, u, method, body, params...)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s", w.Code, w.Body.String())
	}
	var st BreakoutState
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode state: %v", err)
	}
	return st
}

func boWantStatus(t *testing.T, what string, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("%s: status %d want %d (body %s)", what, w.Code, want, w.Body.String())
	}
}

func boSession(t *testing.T, st BreakoutState, title string) BreakoutSession {
	t.Helper()
	for _, s := range st.Sessions {
		if s.Title == title {
			return s
		}
	}
	t.Fatalf("session %q not in state (have %d sessions)", title, len(st.Sessions))
	return BreakoutSession{}
}

// The whole planning run: proposals → review → interest → scheduling → published.
func TestBreakoutPlanningFlow(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "One", "")
	bob, _ := a.Store.findOrCreateUser(ctx, "bob@oglimmer.com", "Bob", "Jones", "")
	carol, _ := a.Store.findOrCreateUser(ctx, "carol@oglimmer.com", "Carol", "Smith", "")
	mkEventForTest(t, a, ctx, admin.ID, "offsite", "2099-10-12", "2099-10-16")
	slug := []string{"slug", "offsite"}
	with := func(kv ...string) []string { return append(append([]string{}, slug...), kv...) }

	// Off: an attendee sees nothing and cannot propose.
	st := boState(t, a.handleGetBreakouts, bob, http.MethodGet, "", slug...)
	if st.Phase != "off" || st.CanPropose || st.IsOrganizer || len(st.People) != 0 {
		t.Fatalf("unexpected off state for an attendee: %+v", st)
	}
	proposal := `{"title":"Search quality","access":"approval","driverIds":["` + bob.ID + `"],"neededIds":["` + carol.ID + `"]}`
	boWantStatus(t, "propose while off",
		boCall(t, a.handleCreateBreakoutSession, bob, http.MethodPost, proposal, slug...), http.StatusForbidden)

	// Only organizers move the phase.
	boWantStatus(t, "attendee moves phase",
		boCall(t, a.handleSaveBreakoutSettings, bob, http.MethodPut, `{"phase":"proposals"}`, slug...), http.StatusForbidden)
	st = boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"proposals"}`, slug...)
	if st.Phase != "proposals" || !st.IsOrganizer {
		t.Fatalf("phase not moved: %+v", st)
	}

	// Phase 1: Bob proposes; it waits for review. Carol sees it, cannot edit it.
	st = boState(t, a.handleCreateBreakoutSession, bob, http.MethodPost, proposal, slug...)
	sq := boSession(t, st, "Search quality")
	if sq.Status != "proposed" || !sq.IsMine || !sq.CanEdit || len(sq.Drivers) != 1 || len(sq.Needed) != 1 {
		t.Fatalf("bob's proposal wrong: %+v", sq)
	}
	st = boState(t, a.handleGetBreakouts, carol, http.MethodGet, "", slug...)
	if got := boSession(t, st, "Search quality"); got.CanEdit || got.MyRole != "needed" {
		t.Fatalf("carol's view of bob's proposal wrong: %+v", got)
	}
	edit := `{"title":"Hijacked","driverIds":["` + carol.ID + `"]}`
	boWantStatus(t, "edit a colleague's proposal",
		boCall(t, a.handleUpdateBreakoutSession, carol, http.MethodPut, edit, with("sessionId", sq.ID)...), http.StatusForbidden)
	boWantStatus(t, "propose without a driver",
		boCall(t, a.handleCreateBreakoutSession, bob, http.MethodPost, `{"title":"No driver"}`, slug...), http.StatusBadRequest)

	// An organizer's own session is approved at once.
	st = boState(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
		`{"title":"Roadmap","access":"open","driverIds":["`+admin.ID+`"]}`, slug...)
	roadmap := boSession(t, st, "Roadmap")
	if roadmap.Status != "approved" {
		t.Fatalf("organizer session should be approved, got %q", roadmap.Status)
	}
	st = boState(t, a.handleCreateBreakoutSession, admin, http.MethodPost,
		`{"title":"Leads only","access":"assigned","driverIds":["`+admin.ID+`"]}`, slug...)
	leads := boSession(t, st, "Leads only")

	// Phase 2: review. Proposals are closed; only organizers rule.
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"review"}`, slug...)
	boWantStatus(t, "propose during review",
		boCall(t, a.handleCreateBreakoutSession, bob, http.MethodPost, proposal, slug...), http.StatusForbidden)
	boWantStatus(t, "attendee approves",
		boCall(t, a.handleSetBreakoutSessionStatus, bob, http.MethodPut, `{"status":"approved"}`, with("sessionId", sq.ID)...), http.StatusForbidden)
	st = boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"approved"}`, with("sessionId", sq.ID)...)
	if got := boSession(t, st, "Search quality"); got.Status != "approved" {
		t.Fatalf("not approved: %+v", got)
	}

	// Interest is not collected before phase 3.
	boWantStatus(t, "interest during review",
		boCall(t, a.handleSetBreakoutInterest, carol, http.MethodPut, `{"interest":"want"}`, with("sessionId", roadmap.ID)...), http.StatusForbidden)

	// Phase 3: interest.
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"interest"}`, slug...)
	st = boState(t, a.handleSetBreakoutInterest, carol, http.MethodPut, `{"interest":"must"}`, with("sessionId", roadmap.ID)...)
	if got := boSession(t, st, "Roadmap"); got.MyInterest != "must" || got.MyAttendance != "yes" || got.Counts.Must != 1 {
		t.Fatalf("open session interest wrong: %+v", got)
	}
	// Bob drives "Search quality" (approval) and also wants "Roadmap".
	boState(t, a.handleSetBreakoutInterest, bob, http.MethodPut, `{"interest":"must"}`, with("sessionId", roadmap.ID)...)
	// An approval session leaves a self-stated interest pending.
	st = boState(t, a.handleSetBreakoutInterest, admin, http.MethodPut, `{"interest":"want"}`, with("sessionId", sq.ID)...)
	if got := boSession(t, st, "Search quality"); got.MyAttendance != "pending" {
		t.Fatalf("approval session should leave interest pending, got %q", got.MyAttendance)
	}
	boWantStatus(t, "interest in an assigned session",
		boCall(t, a.handleSetBreakoutInterest, carol, http.MethodPut, `{"interest":"must"}`, with("sessionId", leads.ID)...), http.StatusForbidden)
	boWantStatus(t, "bad interest value",
		boCall(t, a.handleSetBreakoutInterest, carol, http.MethodPut, `{"interest":"maybe"}`, with("sessionId", roadmap.ID)...), http.StatusBadRequest)

	// Phase 4: scheduling. The draft schedule is hidden from attendees.
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"scheduling"}`, slug...)
	boWantStatus(t, "attendee adds a slot",
		boCall(t, a.handleCreateBreakoutSlot, bob, http.MethodPost, `{"date":"2099-10-13","startTime":"10:00","endTime":"11:00"}`, slug...), http.StatusForbidden)
	boWantStatus(t, "slot outside the event",
		boCall(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{"date":"2099-11-13","startTime":"10:00","endTime":"11:00"}`, slug...), http.StatusBadRequest)
	st = boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{"date":"2099-10-13","startTime":"10:00","endTime":"11:00","label":"Morning"}`, slug...)
	st = boState(t, a.handleCreateBreakoutSlot, admin, http.MethodPost, `{"date":"2099-10-13","startTime":"14:00","endTime":"15:00"}`, slug...)
	if len(st.Slots) != 2 || st.Slots[0].StartTime != "10:00" || st.Slots[0].Date != "2099-10-13" {
		t.Fatalf("slots wrong: %+v", st.Slots)
	}
	morning, afternoon := st.Slots[0].ID, st.Slots[1].ID

	// Both sessions in the morning: Bob drives one and must attend the other,
	// Carol is needed in one and must attend the other → two conflicts.
	boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+morning+`"}`, with("sessionId", sq.ID)...)
	st = boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+morning+`"}`, with("sessionId", roadmap.ID)...)
	if len(st.Conflicts) != 2 {
		t.Fatalf("want 2 conflicts in the shared slot, got %+v", st.Conflicts)
	}
	st = boState(t, a.handleGetBreakouts, bob, http.MethodGet, "", slug...)
	if len(st.Slots) != 0 || boSession(t, st, "Roadmap").SlotID != nil || len(st.Conflicts) != 0 {
		t.Fatalf("the draft schedule leaked to an attendee: %+v", st)
	}
	// Moving one session clears the conflicts.
	st = boState(t, a.handleSetBreakoutSessionSlot, admin, http.MethodPut, `{"slotId":"`+afternoon+`"}`, with("sessionId", roadmap.ID)...)
	if len(st.Conflicts) != 0 {
		t.Fatalf("conflicts should be gone, got %+v", st.Conflicts)
	}

	// Organizers approve the pending person and assign people to the closed session.
	st = boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":"approved"}`, with("sessionId", sq.ID, "userId", admin.ID)...)
	if got := boSession(t, st, "Search quality"); got.MyAttendance != "yes" {
		t.Fatalf("approved person should be in, got %q", got.MyAttendance)
	}
	boWantStatus(t, "attendee assigns people",
		boCall(t, a.handleSetBreakoutPerson, bob, http.MethodPut, `{"decision":"approved"}`, with("sessionId", leads.ID, "userId", bob.ID)...), http.StatusForbidden)
	boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":"approved"}`, with("sessionId", leads.ID, "userId", carol.ID)...)
	// Declining then clearing the decision removes the empty row again.
	boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":"declined"}`, with("sessionId", leads.ID, "userId", bob.ID)...)
	st = boState(t, a.handleSetBreakoutPerson, admin, http.MethodPut, `{"decision":""}`, with("sessionId", leads.ID, "userId", bob.ID)...)
	if got := boSession(t, st, "Leads only"); len(got.People) != 2 {
		t.Fatalf("want driver + carol on the assigned session, got %+v", got.People)
	}

	// Editing a session's people keeps the answers already given.
	reEdit := `{"title":"Roadmap 2100","access":"open","driverIds":["` + admin.ID + `","` + bob.ID + `"]}`
	st = boState(t, a.handleUpdateBreakoutSession, admin, http.MethodPut, reEdit, with("sessionId", roadmap.ID)...)
	rm := boSession(t, st, "Roadmap 2100")
	if len(rm.Drivers) != 2 || rm.Counts.Must != 2 {
		t.Fatalf("edit lost data: drivers=%d counts=%+v", len(rm.Drivers), rm.Counts)
	}

	// Published: everybody sees the schedule and who is in.
	boState(t, a.handleSaveBreakoutSettings, admin, http.MethodPut, `{"phase":"published"}`, slug...)
	st = boState(t, a.handleGetBreakouts, carol, http.MethodGet, "", slug...)
	if len(st.Slots) != 2 {
		t.Fatalf("published slots missing: %+v", st.Slots)
	}
	if got := boSession(t, st, "Leads only"); got.MyAttendance != "yes" {
		t.Fatalf("carol was assigned, got %q", got.MyAttendance)
	}
	rm = boSession(t, st, "Roadmap 2100")
	if rm.SlotID == nil || *rm.SlotID != afternoon || len(rm.Attendees) != 3 {
		t.Fatalf("published session wrong: slot=%v attendees=%+v", rm.SlotID, rm.Attendees)
	}
	if len(rm.People) != 0 {
		t.Fatal("per-person detail must stay organizer-only")
	}

	// Rejecting a scheduled session takes it off the schedule; deleting a slot
	// un-schedules its sessions but keeps them.
	st = boState(t, a.handleSetBreakoutSessionStatus, admin, http.MethodPut, `{"status":"rejected"}`, with("sessionId", sq.ID)...)
	if got := boSession(t, st, "Search quality"); got.SlotID != nil {
		t.Fatal("a rejected session must leave the schedule")
	}
	st = boState(t, a.handleDeleteBreakoutSlot, admin, http.MethodDelete, "", with("slotId", afternoon)...)
	if len(st.Slots) != 1 || boSession(t, st, "Roadmap 2100").SlotID != nil {
		t.Fatalf("slot delete wrong: %+v", st.Slots)
	}

	// The planning steps are in the event's activity log.
	var n int
	if err := a.DB.QueryRowContext(ctx,
		`SELECT count(*) FROM activity_log WHERE action LIKE 'breakout.%'`).Scan(&n); err != nil {
		t.Fatalf("count activity: %v", err)
	}
	if n < 8 {
		t.Errorf("want the planning steps logged, got %d entries", n)
	}
}

// A named (non-admin) organizer has the organizer powers on that event only,
// and only an admin may name organizers.
func TestBreakoutNamedOrganizer(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "One", "")
	bob, _ := a.Store.findOrCreateUser(ctx, "bob@oglimmer.com", "Bob", "Jones", "")
	mkEventForTest(t, a, ctx, admin.ID, "offsite", "2099-10-12", "2099-10-16")
	mkEventForTest(t, a, ctx, admin.ID, "other", "2099-11-12", "2099-11-16")

	boWantStatus(t, "attendee names organizers",
		boCall(t, a.handleSaveBreakoutOrganizers, bob, http.MethodPut, `{"userIds":["`+bob.ID+`"]}`, "slug", "offsite"), http.StatusForbidden)
	boWantStatus(t, "unknown organizer",
		boCall(t, a.handleSaveBreakoutOrganizers, admin, http.MethodPut,
			`{"userIds":["11111111-1111-1111-1111-111111111111"]}`, "slug", "offsite"), http.StatusBadRequest)
	st := boState(t, a.handleSaveBreakoutOrganizers, admin, http.MethodPut, `{"userIds":["`+bob.ID+`"]}`, "slug", "offsite")
	if len(st.Organizers) != 1 || st.Organizers[0].ID != bob.ID {
		t.Fatalf("organizers not saved: %+v", st.Organizers)
	}

	st = boState(t, a.handleSaveBreakoutSettings, bob, http.MethodPut, `{"phase":"proposals","openProposals":false}`, "slug", "offsite")
	if !st.IsOrganizer || st.Phase != "proposals" || st.OpenProposals {
		t.Fatalf("named organizer could not run the planning: %+v", st)
	}
	boWantStatus(t, "organizer hands the role on",
		boCall(t, a.handleSaveBreakoutOrganizers, bob, http.MethodPut, `{"userIds":[]}`, "slug", "offsite"), http.StatusForbidden)
	boWantStatus(t, "organizer of another event",
		boCall(t, a.handleSaveBreakoutSettings, bob, http.MethodPut, `{"phase":"proposals"}`, "slug", "other"), http.StatusForbidden)
	boWantStatus(t, "unknown event",
		boCall(t, a.handleGetBreakouts, bob, http.MethodGet, "", "slug", "nope"), http.StatusNotFound)
}
