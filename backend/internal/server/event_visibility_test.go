package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// visibilityRouter mounts the slug route behind requireEventAccessMiddleware the
// same way router.go does, with u injected as the signed-in user.
func visibilityRouter(a *App, u *User) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), ctxUserKey, u)))
		})
	})
	r.Get("/active-events", a.handleListCurrentEvents)
	r.Group(func(r chi.Router) {
		r.Use(a.requireEventAccessMiddleware)
		r.Get("/events/{slug}", a.handleGetEventBySlug)
		r.Put("/events/{slug}/submission", a.handlePutMySubmission)
	})
	return r
}

func activeSlugs(t *testing.T, a *App, u *User) map[string]bool {
	t.Helper()
	w := httptest.NewRecorder()
	visibilityRouter(a, u).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/active-events", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("active-events: %d %s", w.Code, w.Body.String())
	}
	var evs []ActiveEvent
	if err := json.Unmarshal(w.Body.Bytes(), &evs); err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, e := range evs {
		out[e.Slug] = true
	}
	return out
}

func getStatus(a *App, u *User, method, path string) int {
	w := httptest.NewRecorder()
	visibilityRouter(a, u).ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w.Code
}

// A user removed from an event no longer sees it (list, page, RSVP); attendees
// and admins still do.
func TestEventHiddenFromNonAttendees(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "", "")
	bob, _ := a.Store.findOrCreateUser(ctx, "bob@oglimmer.com", "Bob", "", "")
	carol, _ := a.Store.findOrCreateUser(ctx, "carol@oglimmer.com", "Carol", "", "")
	id := mkEventForTest(t, a, ctx, admin.ID, "porto", "2099-03-15", "2099-03-18")

	// Uninvite carol.
	if _, err := a.DB.ExecContext(ctx,
		`DELETE FROM event_attendees WHERE event_id = $1 AND user_id = $2`, id, carol.ID); err != nil {
		t.Fatal(err)
	}
	adminU := &User{ID: admin.ID, Email: admin.Email, IsAdmin: true}
	bobU := &User{ID: bob.ID, Email: bob.Email}
	carolU := &User{ID: carol.ID, Email: carol.Email}

	if !activeSlugs(t, a, bobU)["porto"] {
		t.Error("attendee bob should see porto in active-events")
	}
	if activeSlugs(t, a, carolU)["porto"] {
		t.Error("uninvited carol must not see porto in active-events")
	}
	if !activeSlugs(t, a, adminU)["porto"] {
		t.Error("admin should see porto in active-events")
	}

	if got := getStatus(a, bobU, http.MethodGet, "/events/porto"); got != http.StatusOK {
		t.Errorf("bob GET /events/porto = %d, want 200", got)
	}
	if got := getStatus(a, adminU, http.MethodGet, "/events/porto"); got != http.StatusOK {
		t.Errorf("admin GET /events/porto = %d, want 200", got)
	}
	if got := getStatus(a, carolU, http.MethodGet, "/events/porto"); got != http.StatusNotFound {
		t.Errorf("carol GET /events/porto = %d, want 404", got)
	}
	// Carol can't RSVP her way back on (that would auto-add her as attendee).
	if got := getStatus(a, carolU, http.MethodPut, "/events/porto/submission"); got != http.StatusNotFound {
		t.Errorf("carol PUT submission = %d, want 404", got)
	}
	if isAttendee(t, a, ctx, id, carol.ID) {
		t.Error("carol must not be re-added")
	}

	// MCP: same rule.
	if _, err := a.resolveUserEventRef(withUser(ctx, carol.ID, carol.Email), "porto"); err == nil {
		t.Error("MCP: carol must not resolve porto")
	}
	if _, err := a.resolveUserEventRef(withUser(ctx, bob.ID, bob.Email), "porto"); err != nil {
		t.Errorf("MCP: bob should resolve porto: %v", err)
	}
	// With no ref, carol has no active event to default to.
	if _, err := a.resolveUserEventRef(withUser(ctx, carol.ID, carol.Email), ""); err == nil {
		t.Error("MCP: carol must not get porto as the implicit event")
	}
}

// A new user is not auto-added to an invite-only event, but is to a normal one.
func TestInviteOnlySkipsNewUsers(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "", "")
	openID := mkEventForTest(t, a, ctx, admin.ID, "frankfurt", "2099-01-25", "2099-01-29")
	inviteID := mkEventForTest(t, a, ctx, admin.ID, "porto", "2099-03-15", "2099-03-18")
	if _, err := a.DB.ExecContext(ctx, `UPDATE events SET invite_only = true WHERE id = $1`, inviteID); err != nil {
		t.Fatal(err)
	}
	e, err := a.Store.loadEventByColumn(ctx, "id", inviteID, time.Now())
	if err != nil || !e.InviteOnly {
		t.Fatalf("loader should expose inviteOnly=true (err %v)", err)
	}

	dave, err := a.Store.findOrCreateUser(ctx, "dave@oglimmer.com", "Dave", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !isAttendee(t, a, ctx, openID, dave.ID) {
		t.Error("new user should join the normal event")
	}
	if isAttendee(t, a, ctx, inviteID, dave.ID) {
		t.Error("new user must not join the invite-only event")
	}
	// And no reminder goes to him for it.
	to, err := a.Store.nonResponderContacts(ctx, inviteID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range to {
		if c.Email == dave.Email {
			t.Error("dave must not be in the invite-only reminder audience")
		}
	}
}

// A REST update that omits inviteOnly keeps the stored value; an explicit value
// still changes it. (The SPA always sends it; other clients may not.)
func TestUpdateEventWithoutInviteOnlyKeepsIt(t *testing.T) {
	a := testDBApp(t)
	ctx := context.Background()
	admin, _ := a.Store.findOrCreateUser(ctx, "admin@oglimmer.com", "Admin", "", "")
	id := mkEventForTest(t, a, ctx, admin.ID, "porto", "2099-03-15", "2099-03-18")

	r := chi.NewRouter()
	r.Put("/api/admin/events/{id}", a.handleUpdateEvent)
	put := func(extra string) {
		t.Helper()
		body := `{"slug":"porto","name":"porto","timezone":"Europe/Paris","startDate":"2099-03-15","endDate":"2099-03-18","submissionDeadlineLocal":"2099-03-15T17:00","reminderHour":9` + extra + `}`
		req := httptest.NewRequest(http.MethodPut, "/api/admin/events/"+id, strings.NewReader(body))
		req = req.WithContext(withAdmin(ctx, admin.ID))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("update: %d %s", w.Code, w.Body.String())
		}
	}
	inviteOnly := func() bool {
		t.Helper()
		e, err := a.Store.loadEventByColumn(ctx, "id", id, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return e.InviteOnly
	}

	if inviteOnly() {
		t.Fatal("new event should default to inviteOnly=false")
	}
	put(`,"inviteOnly":true`)
	if !inviteOnly() {
		t.Fatal("explicit true should set it")
	}
	put(``)
	if !inviteOnly() {
		t.Error("update without inviteOnly must keep true")
	}
	put(`,"inviteOnly":false`)
	if inviteOnly() {
		t.Error("explicit false should clear it")
	}
}
