package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"irlplanner/internal/db"
)

// Breakout-session planning (DESIGN.md §18).
//
// An event's breakout planning runs in phases that the organizers move by hand:
//
//	off → proposals → review → interest → scheduling → published
//
//	proposals  — topics are collected (from everybody, or the organizers only)
//	review     — organizers approve / reject / edit the proposed topics
//	interest   — everybody states their interest in each approved session
//	scheduling — organizers approve people, place sessions in time slots
//	published  — the schedule and each person's sessions are visible to all
//
// Organizers are the admins plus the per-event breakout_organizers. They may do
// everything in every phase; the phase only gates what other people may write.
// All routes are slug-keyed and sit in the authenticated group; authorization is
// checked per handler (breakoutCtx.IsOrganizer), because a non-admin can be an
// organizer for one event.
const (
	breakoutPhaseOff        = "off"
	breakoutPhaseProposals  = "proposals"
	breakoutPhaseReview     = "review"
	breakoutPhaseInterest   = "interest"
	breakoutPhaseScheduling = "scheduling"
	breakoutPhasePublished  = "published"

	breakoutAccessOpen     = "open"
	breakoutAccessApproval = "approval"
	breakoutAccessAssigned = "assigned"

	breakoutStatusProposed = "proposed"
	breakoutStatusApproved = "approved"
	breakoutStatusRejected = "rejected"

	breakoutRoleDriver    = "driver"
	breakoutRoleNeeded    = "needed"
	breakoutRoleSuggested = "suggested"

	breakoutInterestMust    = "must"
	breakoutInterestWant    = "want"
	breakoutInterestCurious = "curious"

	breakoutDecisionApproved = "approved"
	breakoutDecisionDeclined = "declined"

	breakoutAttendYes     = "yes"
	breakoutAttendPending = "pending"
	breakoutAttendNo      = "no"

	breakoutMaxTitle       = 200
	breakoutMaxDescription = 4000
	breakoutMaxLabel       = 100
	breakoutMaxPeople      = 200
)

var breakoutTimeRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func validBreakoutPhase(p string) bool {
	switch p {
	case breakoutPhaseOff, breakoutPhaseProposals, breakoutPhaseReview,
		breakoutPhaseInterest, breakoutPhaseScheduling, breakoutPhasePublished:
		return true
	}
	return false
}

func validBreakoutAccess(v string) bool {
	return v == breakoutAccessOpen || v == breakoutAccessApproval || v == breakoutAccessAssigned
}

func validBreakoutInterest(v string) bool {
	return v == "" || v == breakoutInterestMust || v == breakoutInterestWant || v == breakoutInterestCurious
}

func validBreakoutDecision(v string) bool {
	return v == "" || v == breakoutDecisionApproved || v == breakoutDecisionDeclined
}

// --- API shapes --------------------------------------------------------------

// PersonRef is the minimal public reference to a colleague.
type PersonRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func newPersonRef(id, first, last, email string) PersonRef {
	name := strings.TrimSpace(first + " " + last)
	if name == "" {
		name = email
	}
	return PersonRef{ID: id, Name: name, Email: email}
}

// BreakoutSlot is one time window. Date and times are event-local.
type BreakoutSlot struct {
	ID        string `json:"id"`
	Date      string `json:"date"`      // YYYY-MM-DD
	StartTime string `json:"startTime"` // HH:MM
	EndTime   string `json:"endTime"`   // HH:MM
	Label     string `json:"label"`
}

// BreakoutPerson is one person's full relation to a session (organizer view).
type BreakoutPerson struct {
	PersonRef
	Role       string `json:"role"`
	Interest   string `json:"interest"`
	Decision   string `json:"decision"`
	Attendance string `json:"attendance"` // derived: yes | pending | no
}

// BreakoutCounts is the stated demand for a session.
type BreakoutCounts struct {
	Must    int `json:"must"`
	Want    int `json:"want"`
	Curious int `json:"curious"`
}

// BreakoutSession is a session as one viewer may see it. Fields the viewer may
// not see are left at their zero value / empty list (see buildBreakoutSession).
type BreakoutSession struct {
	ID           string           `json:"id"`
	Title        string           `json:"title"`
	Description  string           `json:"description"`
	Access       string           `json:"access"`
	Status       string           `json:"status"`
	SlotID       *string          `json:"slotId"`
	ProposedBy   *PersonRef       `json:"proposedBy"`
	Drivers      []PersonRef      `json:"drivers"`
	Needed       []PersonRef      `json:"needed"`
	Suggested    []PersonRef      `json:"suggested"`
	Counts       BreakoutCounts   `json:"counts"`
	MyRole       string           `json:"myRole"`
	MyInterest   string           `json:"myInterest"`
	MyAttendance string           `json:"myAttendance"`
	IsMine       bool             `json:"isMine"`
	CanEdit      bool             `json:"canEdit"`
	Attendees    []PersonRef      `json:"attendees"`
	People       []BreakoutPerson `json:"people"`
}

// BreakoutConflict is one person who must be in two or more sessions that sit
// in the same slot. Organizers resolve it by moving a session or declining.
type BreakoutConflict struct {
	SlotID     string    `json:"slotId"`
	Person     PersonRef `json:"person"`
	SessionIDs []string  `json:"sessionIds"`
}

// BreakoutState is the whole breakout picture for one viewer of one event.
type BreakoutState struct {
	Phase         string             `json:"phase"`
	OpenProposals bool               `json:"openProposals"`
	IsOrganizer   bool               `json:"isOrganizer"`
	IsPast        bool               `json:"isPast"`
	CanPropose    bool               `json:"canPropose"`
	Organizers    []PersonRef        `json:"organizers"`
	People        []PersonRef        `json:"people"`
	Slots         []BreakoutSlot     `json:"slots"`
	Sessions      []BreakoutSession  `json:"sessions"`
	Conflicts     []BreakoutConflict `json:"conflicts"`
}

// --- pure rules ----------------------------------------------------------------

// breakoutViewer is who is looking, and at which planning state.
type breakoutViewer struct {
	UserID      string
	IsOrganizer bool
	Phase       string
	IsPast      bool
}

// rawBreakoutSession is a session with everybody's relation to it, before it is
// reduced to what one viewer may see.
type rawBreakoutSession struct {
	ID          string
	Title       string
	Description string
	Access      string
	Status      string
	SlotID      string // "" = not scheduled
	ProposedBy  *PersonRef
	People      []BreakoutPerson
}

// breakoutAttendance derives whether a person is in a session. An organizer's
// decision always wins; drivers and needed people are in by role; otherwise the
// session's access mode decides what a stated interest is worth.
func breakoutAttendance(access, role, interest, decision string) string {
	switch {
	case decision == breakoutDecisionDeclined:
		return breakoutAttendNo
	case decision == breakoutDecisionApproved:
		return breakoutAttendYes
	case role == breakoutRoleDriver || role == breakoutRoleNeeded:
		return breakoutAttendYes
	case interest == "":
		return breakoutAttendNo
	case access == breakoutAccessOpen:
		return breakoutAttendYes
	case access == breakoutAccessApproval:
		return breakoutAttendPending
	default: // assigned: only an organizer's decision puts someone in
		return breakoutAttendNo
	}
}

// breakoutMustAttend reports whether a person cannot miss the session: they
// drive it, are needed in it, or said they need to be there.
func breakoutMustAttend(p BreakoutPerson) bool {
	if p.Attendance == breakoutAttendNo {
		return false
	}
	return p.Role == breakoutRoleDriver || p.Role == breakoutRoleNeeded || p.Interest == breakoutInterestMust
}

// breakoutSessionVisible is the read rule for one session.
func breakoutSessionVisible(v breakoutViewer, status string, isMine bool) bool {
	if v.IsOrganizer {
		return true
	}
	if v.Phase == breakoutPhaseOff {
		return false
	}
	if isMine || status == breakoutStatusApproved {
		return true
	}
	// While topics are still being collected and reviewed, everybody sees the
	// open proposals so the same topic is not proposed twice.
	return status == breakoutStatusProposed &&
		(v.Phase == breakoutPhaseProposals || v.Phase == breakoutPhaseReview)
}

// canProposeBreakout is the write rule for creating a session.
func canProposeBreakout(v breakoutViewer, openProposals bool) bool {
	if v.IsOrganizer {
		return true
	}
	return v.Phase == breakoutPhaseProposals && openProposals && !v.IsPast
}

// canEditBreakoutSession is the write rule for changing a session's content.
// A proposer may rework their own topic until the organizers have ruled on it.
func canEditBreakoutSession(v breakoutViewer, status string, isMine bool) bool {
	if v.IsOrganizer {
		return true
	}
	return isMine && status == breakoutStatusProposed && v.Phase == breakoutPhaseProposals && !v.IsPast
}

// buildBreakoutSession reduces a raw session to what the viewer may see. ok is
// false when the session is hidden from the viewer.
func buildBreakoutSession(raw rawBreakoutSession, v breakoutViewer) (BreakoutSession, bool) {
	isMine := raw.ProposedBy != nil && raw.ProposedBy.ID == v.UserID
	if !breakoutSessionVisible(v, raw.Status, isMine) {
		return BreakoutSession{}, false
	}
	published := v.Phase == breakoutPhasePublished
	s := BreakoutSession{
		ID:           raw.ID,
		Title:        raw.Title,
		Description:  raw.Description,
		Access:       raw.Access,
		Status:       raw.Status,
		ProposedBy:   raw.ProposedBy,
		Drivers:      []PersonRef{},
		Needed:       []PersonRef{},
		Suggested:    []PersonRef{},
		Attendees:    []PersonRef{},
		People:       []BreakoutPerson{},
		MyAttendance: breakoutAttendNo,
		IsMine:       isMine,
		CanEdit:      canEditBreakoutSession(v, raw.Status, isMine),
	}
	// The schedule is a draft until it is published.
	if raw.SlotID != "" && (v.IsOrganizer || published) {
		slot := raw.SlotID
		s.SlotID = &slot
	}
	for _, p := range raw.People {
		switch p.Role {
		case breakoutRoleDriver:
			s.Drivers = append(s.Drivers, p.PersonRef)
		case breakoutRoleNeeded:
			s.Needed = append(s.Needed, p.PersonRef)
		case breakoutRoleSuggested:
			// A proposer's guess about colleagues; only they and the
			// organizers see it.
			if v.IsOrganizer || isMine {
				s.Suggested = append(s.Suggested, p.PersonRef)
			}
		}
		switch p.Interest {
		case breakoutInterestMust:
			s.Counts.Must++
		case breakoutInterestWant:
			s.Counts.Want++
		case breakoutInterestCurious:
			s.Counts.Curious++
		}
		if p.ID == v.UserID {
			s.MyRole = p.Role
			s.MyInterest = p.Interest
			s.MyAttendance = p.Attendance
		}
		if p.Attendance == breakoutAttendYes && (v.IsOrganizer || published) {
			s.Attendees = append(s.Attendees, p.PersonRef)
		}
	}
	if v.IsOrganizer {
		s.People = append(s.People, raw.People...)
	}
	return s, true
}

// breakoutConflicts lists every person who must be in two or more approved
// sessions placed in the same slot. Output order is stable (slot, then name).
func breakoutConflicts(sessions []rawBreakoutSession) []BreakoutConflict {
	type key struct{ slot, user string }
	byKey := map[key]*BreakoutConflict{}
	order := []key{}
	for _, s := range sessions {
		if s.SlotID == "" || s.Status != breakoutStatusApproved {
			continue
		}
		for _, p := range s.People {
			if !breakoutMustAttend(p) {
				continue
			}
			k := key{s.SlotID, p.ID}
			c, ok := byKey[k]
			if !ok {
				c = &BreakoutConflict{SlotID: s.SlotID, Person: p.PersonRef}
				byKey[k] = c
				order = append(order, k)
			}
			c.SessionIDs = append(c.SessionIDs, s.ID)
		}
	}
	out := []BreakoutConflict{}
	for _, k := range order {
		if c := byKey[k]; len(c.SessionIDs) > 1 {
			out = append(out, *c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SlotID != out[j].SlotID {
			return out[i].SlotID < out[j].SlotID
		}
		return out[i].Person.Name < out[j].Person.Name
	})
	return out
}

// --- request validation --------------------------------------------------------

type breakoutSessionReq struct {
	Title        string   `json:"title"`
	Description  string   `json:"description"`
	Access       string   `json:"access"`
	DriverIDs    []string `json:"driverIds"`
	NeededIDs    []string `json:"neededIds"`
	SuggestedIDs []string `json:"suggestedIds"`
}

// breakoutRoleAssignment is one (person, role) pair to store with a session.
type breakoutRoleAssignment struct {
	UserID string
	Role   string
}

// normalize trims and validates the request and flattens the three people lists
// into one role per person. A person named in several lists keeps the strongest
// role (driver > needed > suggested).
func (req *breakoutSessionReq) normalize() ([]breakoutRoleAssignment, error) {
	req.Title = strings.TrimSpace(req.Title)
	req.Description = strings.TrimSpace(req.Description)
	if req.Title == "" {
		return nil, errors.New("a session needs a topic")
	}
	if len(req.Title) > breakoutMaxTitle {
		return nil, fmt.Errorf("the topic is too long (max %d characters)", breakoutMaxTitle)
	}
	if len(req.Description) > breakoutMaxDescription {
		return nil, fmt.Errorf("the description is too long (max %d characters)", breakoutMaxDescription)
	}
	if req.Access == "" {
		req.Access = breakoutAccessOpen
	}
	if !validBreakoutAccess(req.Access) {
		return nil, errors.New("access must be open, approval or assigned")
	}

	seen := map[string]bool{}
	roles := []breakoutRoleAssignment{}
	add := func(ids []string, role string) error {
		for _, id := range ids {
			id = strings.ToLower(strings.TrimSpace(id))
			if !uuidRe.MatchString(id) {
				return errors.New("unknown person")
			}
			if seen[id] {
				continue
			}
			seen[id] = true
			roles = append(roles, breakoutRoleAssignment{UserID: id, Role: role})
		}
		return nil
	}
	if err := add(req.DriverIDs, breakoutRoleDriver); err != nil {
		return nil, err
	}
	drivers := len(roles)
	if err := add(req.NeededIDs, breakoutRoleNeeded); err != nil {
		return nil, err
	}
	if err := add(req.SuggestedIDs, breakoutRoleSuggested); err != nil {
		return nil, err
	}
	if drivers == 0 {
		return nil, errors.New("a session needs at least one person who drives it")
	}
	if len(roles) > breakoutMaxPeople {
		return nil, fmt.Errorf("too many people on one session (max %d)", breakoutMaxPeople)
	}
	return roles, nil
}

type breakoutSlotReq struct {
	Date      string `json:"date"`
	StartTime string `json:"startTime"`
	EndTime   string `json:"endTime"`
	Label     string `json:"label"`
}

// normalize validates a slot against the event's date range. Times are "HH:MM"
// strings, so a plain string comparison orders them.
func (req *breakoutSlotReq) normalize(eventStart, eventEnd time.Time) (time.Time, error) {
	req.Label = strings.TrimSpace(req.Label)
	if len(req.Label) > breakoutMaxLabel {
		return time.Time{}, fmt.Errorf("the label is too long (max %d characters)", breakoutMaxLabel)
	}
	day, err := parseDate(req.Date)
	if err != nil {
		return time.Time{}, errors.New("date must be YYYY-MM-DD")
	}
	es := eventStart.Format(dateLayout)
	ee := eventEnd.Format(dateLayout)
	if req.Date < es || req.Date > ee {
		return time.Time{}, errors.New("the slot must be on a day of the event")
	}
	if !breakoutTimeRe.MatchString(req.StartTime) || !breakoutTimeRe.MatchString(req.EndTime) {
		return time.Time{}, errors.New("times must be HH:MM")
	}
	if req.EndTime <= req.StartTime {
		return time.Time{}, errors.New("the slot must end after it starts")
	}
	return day, nil
}

// --- request context -----------------------------------------------------------

// breakoutCtx is the event + caller every breakout handler starts from.
type breakoutCtx struct {
	EventID       string
	Phase         string
	OpenProposals bool
	IsPast        bool
	Start, End    time.Time
	User          *User
	IsOrganizer   bool
}

func (bc *breakoutCtx) viewer() breakoutViewer {
	return breakoutViewer{UserID: bc.User.ID, IsOrganizer: bc.IsOrganizer, Phase: bc.Phase, IsPast: bc.IsPast}
}

// breakoutContext resolves the {slug} event and the caller's organizer status.
// It writes the error response itself and returns ok=false when it did.
func (a *App) breakoutContext(w http.ResponseWriter, r *http.Request) (*breakoutCtx, bool) {
	slug := strings.ToLower(chi.URLParam(r, "slug"))
	user := currentUser(r)
	bc := &breakoutCtx{User: user}
	var tz string
	var named bool
	err := a.DB.QueryRowContext(r.Context(),
		`SELECT e.id, e.breakout_phase, e.breakout_open_proposals, e.timezone, e.start_date, e.end_date,
		        EXISTS (SELECT 1 FROM breakout_organizers o WHERE o.event_id = e.id AND o.user_id = $2)
		   FROM events e WHERE e.slug = $1`, slug, user.ID).
		Scan(&bc.EventID, &bc.Phase, &bc.OpenProposals, &tz, &bc.Start, &bc.End, &named)
	if err == sql.ErrNoRows {
		writeErr(w, http.StatusNotFound, "event not found")
		return nil, false
	}
	if err != nil {
		serverErr(w, r, err, "db error")
		return nil, false
	}
	loc, lerr := loadLocation(tz)
	if lerr != nil {
		loc = time.UTC
	}
	bc.IsPast = isEventPast(bc.End, loc, time.Now())
	bc.IsOrganizer = user.IsAdmin || named
	return bc, true
}

// organizerContext is breakoutContext plus the organizer gate.
func (a *App) organizerContext(w http.ResponseWriter, r *http.Request) (*breakoutCtx, bool) {
	bc, ok := a.breakoutContext(w, r)
	if !ok {
		return nil, false
	}
	if !bc.IsOrganizer {
		writeErr(w, http.StatusForbidden, "breakout organizers only")
		return nil, false
	}
	return bc, true
}

// breakoutSessionRow is the slice of a session the write handlers decide on.
type breakoutSessionRow struct {
	ID         string
	Title      string
	Access     string
	Status     string
	ProposedBy sql.NullString
}

// sessionFromRequest loads the {sessionId} session, scoped to the event. It
// writes a 404 itself when the session is not part of this event.
func (a *App) sessionFromRequest(w http.ResponseWriter, r *http.Request, bc *breakoutCtx) (*breakoutSessionRow, bool) {
	id := strings.ToLower(chi.URLParam(r, "sessionId"))
	if !uuidRe.MatchString(id) {
		writeErr(w, http.StatusNotFound, "session not found")
		return nil, false
	}
	s := &breakoutSessionRow{}
	err := a.DB.QueryRowContext(r.Context(),
		`SELECT id, title, access, status, proposed_by FROM breakout_sessions WHERE id = $1 AND event_id = $2`,
		id, bc.EventID).Scan(&s.ID, &s.Title, &s.Access, &s.Status, &s.ProposedBy)
	if err == sql.ErrNoRows {
		writeErr(w, http.StatusNotFound, "session not found")
		return nil, false
	}
	if err != nil {
		serverErr(w, r, err, "db error")
		return nil, false
	}
	return s, true
}

// --- reads -----------------------------------------------------------------------

func (a *App) handleGetBreakouts(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.breakoutContext(w, r)
	if !ok {
		return
	}
	a.writeBreakoutState(w, r, bc)
}

// writeBreakoutState answers with the viewer's fresh state. Every mutation ends
// here too, so the SPA never has to patch its copy by hand.
func (a *App) writeBreakoutState(w http.ResponseWriter, r *http.Request, bc *breakoutCtx) {
	st, err := a.loadBreakoutState(r.Context(), bc)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *App) loadBreakoutState(ctx context.Context, bc *breakoutCtx) (*BreakoutState, error) {
	v := bc.viewer()
	st := &BreakoutState{
		Phase:         bc.Phase,
		OpenProposals: bc.OpenProposals,
		IsOrganizer:   bc.IsOrganizer,
		IsPast:        bc.IsPast,
		CanPropose:    canProposeBreakout(v, bc.OpenProposals),
		Organizers:    []PersonRef{},
		People:        []PersonRef{},
		Slots:         []BreakoutSlot{},
		Sessions:      []BreakoutSession{},
		Conflicts:     []BreakoutConflict{},
	}
	// Planning not started: there is nothing for a non-organizer to see.
	if bc.Phase == breakoutPhaseOff && !bc.IsOrganizer {
		return st, nil
	}

	var err error
	if st.Organizers, err = a.loadBreakoutPersonRefs(ctx,
		`SELECT u.id, u.first_name, u.last_name, u.email
		   FROM breakout_organizers o JOIN users u ON u.id = o.user_id
		  WHERE o.event_id = $1 AND NOT u.archived
		  ORDER BY u.first_name, u.last_name, u.email`, bc.EventID); err != nil {
		return nil, err
	}
	// The picker directory: the event's attendees.
	if st.People, err = a.loadBreakoutPersonRefs(ctx,
		`SELECT u.id, u.first_name, u.last_name, u.email
		   FROM event_attendees ea JOIN users u ON u.id = ea.user_id
		  WHERE ea.event_id = $1 AND NOT u.archived
		  ORDER BY u.first_name, u.last_name, u.email`, bc.EventID); err != nil {
		return nil, err
	}

	raw, err := a.loadRawBreakoutSessions(ctx, bc.EventID)
	if err != nil {
		return nil, err
	}
	for _, rs := range raw {
		if s, ok := buildBreakoutSession(rs, v); ok {
			st.Sessions = append(st.Sessions, s)
		}
	}

	// The schedule is a draft until it is published.
	if bc.IsOrganizer || bc.Phase == breakoutPhasePublished {
		if st.Slots, err = a.loadBreakoutSlots(ctx, bc.EventID); err != nil {
			return nil, err
		}
	}
	if bc.IsOrganizer {
		st.Conflicts = breakoutConflicts(raw)
	}
	return st, nil
}

func (a *App) loadBreakoutPersonRefs(ctx context.Context, query, eventID string) ([]PersonRef, error) {
	rows, err := a.DB.QueryContext(ctx, query, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PersonRef{}
	for rows.Next() {
		var id, first, last, email string
		if err := rows.Scan(&id, &first, &last, &email); err != nil {
			return nil, err
		}
		out = append(out, newPersonRef(id, first, last, email))
	}
	return out, rows.Err()
}

func (a *App) loadBreakoutSlots(ctx context.Context, eventID string) ([]BreakoutSlot, error) {
	rows, err := a.DB.QueryContext(ctx,
		`SELECT id, slot_date, start_time, end_time, label FROM breakout_slots
		  WHERE event_id = $1 ORDER BY slot_date, start_time, end_time, created_at`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BreakoutSlot{}
	for rows.Next() {
		var s BreakoutSlot
		var day time.Time
		if err := rows.Scan(&s.ID, &day, &s.StartTime, &s.EndTime, &s.Label); err != nil {
			return nil, err
		}
		s.Date = day.Format(dateLayout)
		out = append(out, s)
	}
	return out, rows.Err()
}

// loadRawBreakoutSessions loads every session of the event, oldest first, with
// each person's relation and derived attendance.
func (a *App) loadRawBreakoutSessions(ctx context.Context, eventID string) ([]rawBreakoutSession, error) {
	rows, err := a.DB.QueryContext(ctx,
		`SELECT s.id, s.title, s.description, s.access, s.status, s.slot_id,
		        u.id, u.first_name, u.last_name, u.email
		   FROM breakout_sessions s LEFT JOIN users u ON u.id = s.proposed_by
		  WHERE s.event_id = $1 ORDER BY s.created_at, s.id`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rawBreakoutSession{}
	index := map[string]int{}
	for rows.Next() {
		var s rawBreakoutSession
		var slot, uid, first, last, email sql.NullString
		if err := rows.Scan(&s.ID, &s.Title, &s.Description, &s.Access, &s.Status, &slot,
			&uid, &first, &last, &email); err != nil {
			return nil, err
		}
		s.SlotID = slot.String
		if uid.Valid {
			ref := newPersonRef(uid.String, first.String, last.String, email.String)
			s.ProposedBy = &ref
		}
		index[s.ID] = len(out)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	prows, err := a.DB.QueryContext(ctx,
		`SELECT p.session_id, u.id, u.first_name, u.last_name, u.email, p.role, p.interest, p.decision
		   FROM breakout_session_people p
		   JOIN breakout_sessions s ON s.id = p.session_id
		   JOIN users u ON u.id = p.user_id
		  WHERE s.event_id = $1 AND NOT u.archived
		  ORDER BY u.first_name, u.last_name, u.email`, eventID)
	if err != nil {
		return nil, err
	}
	defer prows.Close()
	for prows.Next() {
		var sessionID, id, first, last, email string
		var p BreakoutPerson
		if err := prows.Scan(&sessionID, &id, &first, &last, &email, &p.Role, &p.Interest, &p.Decision); err != nil {
			return nil, err
		}
		i, ok := index[sessionID]
		if !ok {
			continue
		}
		p.PersonRef = newPersonRef(id, first, last, email)
		p.Attendance = breakoutAttendance(out[i].Access, p.Role, p.Interest, p.Decision)
		out[i].People = append(out[i].People, p)
	}
	return out, prows.Err()
}

// --- organizer: settings -------------------------------------------------------

type breakoutSettingsReq struct {
	Phase         string `json:"phase"`
	OpenProposals *bool  `json:"openProposals"`
}

// handleSaveBreakoutSettings moves the planning phase and/or switches who may
// propose topics. Organizers may move the phase in any direction.
func (a *App) handleSaveBreakoutSettings(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	var req breakoutSettingsReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Phase == "" {
		req.Phase = bc.Phase
	}
	if !validBreakoutPhase(req.Phase) {
		writeErr(w, http.StatusBadRequest, "unknown phase")
		return
	}
	open := bc.OpenProposals
	if req.OpenProposals != nil {
		open = *req.OpenProposals
	}

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(),
		`UPDATE events SET breakout_phase = $1, breakout_open_proposals = $2 WHERE id = $3`,
		req.Phase, open, bc.EventID); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if req.Phase != bc.Phase {
		summary := fmt.Sprintf("%s moved breakout planning from %q to %q", bc.User.Email, bc.Phase, req.Phase)
		if err := a.logBreakout(r.Context(), tx, bc, "", actionBreakoutPhaseChanged, summary); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	bc.Phase, bc.OpenProposals = req.Phase, open
	a.writeBreakoutState(w, r, bc)
}

type breakoutOrganizersReq struct {
	UserIDs []string `json:"userIds"`
}

// handleSaveBreakoutOrganizers replaces the event's named organizers. Admin
// only: an organizer can run the planning but cannot hand the role on.
func (a *App) handleSaveBreakoutOrganizers(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.breakoutContext(w, r)
	if !ok {
		return
	}
	if !bc.User.IsAdmin {
		writeErr(w, http.StatusForbidden, "admin only")
		return
	}
	var req breakoutOrganizersReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ids := []string{}
	seen := map[string]bool{}
	for _, id := range req.UserIDs {
		id = strings.ToLower(strings.TrimSpace(id))
		if !uuidRe.MatchString(id) {
			writeErr(w, http.StatusBadRequest, "unknown person")
			return
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(),
		`DELETE FROM breakout_organizers WHERE event_id = $1`, bc.EventID); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	for _, id := range ids {
		known, err := breakoutUserExists(r.Context(), tx, id)
		if err != nil {
			serverErr(w, r, err, "db error")
			return
		}
		if !known {
			writeErr(w, http.StatusBadRequest, "unknown person")
			return
		}
		if _, err := tx.ExecContext(r.Context(),
			`INSERT INTO breakout_organizers (event_id, user_id) VALUES ($1, $2)`, bc.EventID, id); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
	}
	summary := fmt.Sprintf("%s set the breakout organizers (%d named)", bc.User.Email, len(ids))
	if err := a.logBreakout(r.Context(), tx, bc, "", actionBreakoutOrganizersSaved, summary); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if err := tx.Commit(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

// --- sessions --------------------------------------------------------------------

// handleCreateBreakoutSession proposes a topic. A proposal by an organizer is
// approved at once; anybody else's waits for the review phase.
func (a *App) handleCreateBreakoutSession(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.breakoutContext(w, r)
	if !ok {
		return
	}
	if !canProposeBreakout(bc.viewer(), bc.OpenProposals) {
		writeErr(w, http.StatusForbidden, "topics cannot be proposed right now")
		return
	}
	var req breakoutSessionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	roles, verr := req.normalize()
	if verr != nil {
		writeErr(w, http.StatusBadRequest, verr.Error())
		return
	}
	status := breakoutStatusProposed
	if bc.IsOrganizer {
		status = breakoutStatusApproved
	}

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()
	var id string
	if err := tx.QueryRowContext(r.Context(),
		`INSERT INTO breakout_sessions (event_id, title, description, access, status, proposed_by)
		 VALUES ($1,$2,$3,$4,$5,$6) RETURNING id`,
		bc.EventID, req.Title, req.Description, req.Access, status, bc.User.ID).Scan(&id); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if known, err := setBreakoutRoles(r.Context(), tx, id, roles); err != nil {
		serverErr(w, r, err, "db error")
		return
	} else if !known {
		writeErr(w, http.StatusBadRequest, "unknown person")
		return
	}
	summary := fmt.Sprintf("%s proposed the breakout session %q", bc.User.Email, req.Title)
	if err := a.logBreakout(r.Context(), tx, bc, bc.User.Email, actionBreakoutSessionProposed, summary); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if err := tx.Commit(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

// handleUpdateBreakoutSession edits a session's topic, access mode and people.
func (a *App) handleUpdateBreakoutSession(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.breakoutContext(w, r)
	if !ok {
		return
	}
	s, ok := a.sessionFromRequest(w, r, bc)
	if !ok {
		return
	}
	isMine := s.ProposedBy.Valid && s.ProposedBy.String == bc.User.ID
	if !canEditBreakoutSession(bc.viewer(), s.Status, isMine) {
		writeErr(w, http.StatusForbidden, "this session can no longer be edited")
		return
	}
	var req breakoutSessionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	roles, verr := req.normalize()
	if verr != nil {
		writeErr(w, http.StatusBadRequest, verr.Error())
		return
	}

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(),
		`UPDATE breakout_sessions SET title = $1, description = $2, access = $3, updated_at = now() WHERE id = $4`,
		req.Title, req.Description, req.Access, s.ID); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if known, err := setBreakoutRoles(r.Context(), tx, s.ID, roles); err != nil {
		serverErr(w, r, err, "db error")
		return
	} else if !known {
		writeErr(w, http.StatusBadRequest, "unknown person")
		return
	}
	summary := fmt.Sprintf("%s edited the breakout session %q", bc.User.Email, req.Title)
	if err := a.logBreakout(r.Context(), tx, bc, "", actionBreakoutSessionUpdated, summary); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if err := tx.Commit(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

type breakoutStatusReq struct {
	Status string `json:"status"`
}

// handleSetBreakoutSessionStatus is the organizers' approve / reject call. A
// rejected session also leaves the schedule.
func (a *App) handleSetBreakoutSessionStatus(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	s, ok := a.sessionFromRequest(w, r, bc)
	if !ok {
		return
	}
	var req breakoutStatusReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	switch req.Status {
	case breakoutStatusProposed, breakoutStatusApproved, breakoutStatusRejected:
	default:
		writeErr(w, http.StatusBadRequest, "status must be proposed, approved or rejected")
		return
	}

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(),
		`UPDATE breakout_sessions
		    SET status = $1, updated_at = now(),
		        slot_id = CASE WHEN $1 = 'approved' THEN slot_id ELSE NULL END
		  WHERE id = $2`, req.Status, s.ID); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if req.Status != s.Status {
		summary := fmt.Sprintf("%s set the breakout session %q to %s", bc.User.Email, s.Title, req.Status)
		if err := a.logBreakout(r.Context(), tx, bc, "", actionBreakoutSessionReviewed, summary); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
	}
	if err := tx.Commit(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

type breakoutSessionSlotReq struct {
	SlotID *string `json:"slotId"`
}

// handleSetBreakoutSessionSlot places an approved session in a slot, or takes it
// off the schedule (slotId null).
func (a *App) handleSetBreakoutSessionSlot(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	s, ok := a.sessionFromRequest(w, r, bc)
	if !ok {
		return
	}
	var req breakoutSessionSlotReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	var slot interface{}
	if req.SlotID != nil && *req.SlotID != "" {
		if s.Status != breakoutStatusApproved {
			writeErr(w, http.StatusConflict, "only an approved session can be scheduled")
			return
		}
		id := strings.ToLower(*req.SlotID)
		if !uuidRe.MatchString(id) {
			writeErr(w, http.StatusBadRequest, "unknown slot")
			return
		}
		var exists bool
		if err := a.DB.QueryRowContext(r.Context(),
			`SELECT EXISTS (SELECT 1 FROM breakout_slots WHERE id = $1 AND event_id = $2)`,
			id, bc.EventID).Scan(&exists); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
		if !exists {
			writeErr(w, http.StatusBadRequest, "unknown slot")
			return
		}
		slot = id
	}
	if _, err := a.DB.ExecContext(r.Context(),
		`UPDATE breakout_sessions SET slot_id = $1, updated_at = now() WHERE id = $2`, slot, s.ID); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

type breakoutInterestReq struct {
	Interest string `json:"interest"`
}

// handleSetBreakoutInterest records the caller's own interest in a session.
// Only in the "interest" phase, only for approved sessions that take a
// self-stated interest (open / approval).
func (a *App) handleSetBreakoutInterest(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.breakoutContext(w, r)
	if !ok {
		return
	}
	s, ok := a.sessionFromRequest(w, r, bc)
	if !ok {
		return
	}
	var req breakoutInterestReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !validBreakoutInterest(req.Interest) {
		writeErr(w, http.StatusBadRequest, "interest must be must, want, curious or empty")
		return
	}
	switch {
	case bc.Phase != breakoutPhaseInterest:
		writeErr(w, http.StatusForbidden, "interest is not being collected right now")
		return
	case bc.IsPast:
		writeErr(w, http.StatusForbidden, "this event has ended")
		return
	case s.Status != breakoutStatusApproved:
		writeErr(w, http.StatusConflict, "this session is not approved")
		return
	case s.Access == breakoutAccessAssigned:
		writeErr(w, http.StatusForbidden, "the organizers assign the people for this session")
		return
	}
	if err := upsertBreakoutPerson(r.Context(), a.DB, s.ID, bc.User.ID, &req.Interest, nil); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

type breakoutPersonReq struct {
	Interest *string `json:"interest"`
	Decision *string `json:"decision"`
}

// handleSetBreakoutPerson is the organizers' call on one person in one session:
// approve or decline them (decision), and/or correct their stated interest. An
// "approved" decision on somebody with no relation yet is how people are
// assigned to a session.
func (a *App) handleSetBreakoutPerson(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	s, ok := a.sessionFromRequest(w, r, bc)
	if !ok {
		return
	}
	userID := strings.ToLower(chi.URLParam(r, "userId"))
	var req breakoutPersonReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Interest != nil && !validBreakoutInterest(*req.Interest) {
		writeErr(w, http.StatusBadRequest, "interest must be must, want, curious or empty")
		return
	}
	if req.Decision != nil && !validBreakoutDecision(*req.Decision) {
		writeErr(w, http.StatusBadRequest, "decision must be approved, declined or empty")
		return
	}
	known := uuidRe.MatchString(userID)
	if known {
		var err error
		if known, err = breakoutUserExists(r.Context(), a.DB, userID); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
	}
	if !known {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err := upsertBreakoutPerson(r.Context(), a.DB, s.ID, userID, req.Interest, req.Decision); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

// --- slots -----------------------------------------------------------------------

func (a *App) handleCreateBreakoutSlot(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	var req breakoutSlotReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	day, verr := req.normalize(bc.Start, bc.End)
	if verr != nil {
		writeErr(w, http.StatusBadRequest, verr.Error())
		return
	}
	if _, err := a.DB.ExecContext(r.Context(),
		`INSERT INTO breakout_slots (event_id, slot_date, start_time, end_time, label) VALUES ($1,$2,$3,$4,$5)`,
		bc.EventID, day, req.StartTime, req.EndTime, req.Label); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

func (a *App) handleUpdateBreakoutSlot(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	slotID := strings.ToLower(chi.URLParam(r, "slotId"))
	var req breakoutSlotReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	day, verr := req.normalize(bc.Start, bc.End)
	if verr != nil {
		writeErr(w, http.StatusBadRequest, verr.Error())
		return
	}
	if !uuidRe.MatchString(slotID) {
		writeErr(w, http.StatusNotFound, "slot not found")
		return
	}
	res, err := a.DB.ExecContext(r.Context(),
		`UPDATE breakout_slots SET slot_date = $1, start_time = $2, end_time = $3, label = $4
		  WHERE id = $5 AND event_id = $6`,
		day, req.StartTime, req.EndTime, req.Label, slotID, bc.EventID)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, http.StatusNotFound, "slot not found")
		return
	}
	a.writeBreakoutState(w, r, bc)
}

// handleDeleteBreakoutSlot removes a slot. Sessions placed in it go back to
// "not scheduled" (ON DELETE SET NULL); no session is lost. Idempotent.
func (a *App) handleDeleteBreakoutSlot(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	slotID := strings.ToLower(chi.URLParam(r, "slotId"))
	if uuidRe.MatchString(slotID) {
		if _, err := a.DB.ExecContext(r.Context(),
			`DELETE FROM breakout_slots WHERE id = $1 AND event_id = $2`, slotID, bc.EventID); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
	}
	a.writeBreakoutState(w, r, bc)
}

// --- write helpers -------------------------------------------------------------

// breakoutPeopleCleanup drops rows that no longer say anything.
const breakoutPeopleCleanup = `DELETE FROM breakout_session_people
	WHERE session_id = $1 AND role = '' AND interest = '' AND decision = ''`

func breakoutUserExists(ctx context.Context, q db.Exec, userID string) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM users WHERE id = $1 AND NOT archived)`, userID).Scan(&ok)
	return ok, err
}

// setBreakoutRoles replaces the roles of a session with the given set. A
// person's interest and decision are kept; only the role column is rewritten.
// known is false (and nothing useful was written — the caller rolls back) when
// one of the ids is not an active user.
func setBreakoutRoles(ctx context.Context, tx *sql.Tx, sessionID string, roles []breakoutRoleAssignment) (known bool, err error) {
	if _, err := tx.ExecContext(ctx,
		`UPDATE breakout_session_people SET role = '' WHERE session_id = $1`, sessionID); err != nil {
		return false, err
	}
	for _, ra := range roles {
		ok, err := breakoutUserExists(ctx, tx, ra.UserID)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, nil
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO breakout_session_people (session_id, user_id, role) VALUES ($1,$2,$3)
			 ON CONFLICT (session_id, user_id) DO UPDATE SET role = EXCLUDED.role`,
			sessionID, ra.UserID, ra.Role); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, breakoutPeopleCleanup, sessionID); err != nil {
		return false, err
	}
	return true, nil
}

// upsertBreakoutPerson writes a person's interest and/or decision for a
// session, leaving a nil field as it was.
func upsertBreakoutPerson(ctx context.Context, pool *sql.DB, sessionID, userID string, interest, decision *string) error {
	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO breakout_session_people (session_id, user_id) VALUES ($1,$2)
		 ON CONFLICT (session_id, user_id) DO NOTHING`, sessionID, userID); err != nil {
		return err
	}
	if interest != nil {
		if _, err := tx.ExecContext(ctx,
			`UPDATE breakout_session_people SET interest = $1 WHERE session_id = $2 AND user_id = $3`,
			*interest, sessionID, userID); err != nil {
			return err
		}
	}
	if decision != nil {
		if _, err := tx.ExecContext(ctx,
			`UPDATE breakout_session_people SET decision = $1 WHERE session_id = $2 AND user_id = $3`,
			*decision, sessionID, userID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, breakoutPeopleCleanup, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// logBreakout appends a breakout entry to the event's activity log.
func (a *App) logBreakout(ctx context.Context, q db.Exec, bc *breakoutCtx, subjectEmail, action, summary string) error {
	actorID := bc.User.ID
	return a.logActivity(ctx, q, bc.EventID, &actorID, bc.User.Email, subjectEmail, action, summary, nil, false)
}
