package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"irlplanner/internal/metrics"
)

// EventDay is one typed calendar day of an event.
type EventDay struct {
	Date string `json:"date"` // YYYY-MM-DD (event-local)
	Type string `json:"type"` // "travel" | "event"
}

// Event is the full event config returned to admins. Attendee views read the
// same shape (all fields here are non-sensitive event metadata).
type Event struct {
	ID                      string    `json:"id"`
	Slug                    string    `json:"slug"`
	Name                    string    `json:"name"`
	Country                 string    `json:"country"`
	City                    string    `json:"city"`
	HotelName               string    `json:"hotelName"`
	HotelAddress            string    `json:"hotelAddress"`
	HotelLink               string    `json:"hotelLink"`
	Timezone                string    `json:"timezone"`
	StartDate               string    `json:"startDate"`               // YYYY-MM-DD
	EndDate                 string    `json:"endDate"`                 // YYYY-MM-DD
	SubmissionDeadline      time.Time `json:"submissionDeadline"`      // UTC instant
	SubmissionDeadlineLocal string    `json:"submissionDeadlineLocal"` // wall-clock in event tz, for form prefill
	ReminderDaysBefore      int       `json:"reminderDaysBefore"`
	WeeklyReminders         bool      `json:"weeklyReminders"`
	ReminderHour            int       `json:"reminderHour"`
	DailyActivityEmail      bool      `json:"dailyActivityEmail"`
	// InviteOnly stops later-created users from being auto-added to this event
	// (addUserToOpenEvents). The attendee list is then fully admin-managed.
	InviteOnly bool `json:"inviteOnly"`
	// Message templates for the Messaging tab. Empty string ⇒ no override; the
	// backend renders a generated default instead (see messaging.go). Edited via
	// PUT /api/admin/events/{id}/messaging.
	InviteSubject         string     `json:"inviteSubject"`
	InviteBody            string     `json:"inviteBody"`
	ReminderSubject       string     `json:"reminderSubject"`
	ReminderBody          string     `json:"reminderBody"`
	FlightReminderSubject string     `json:"flightReminderSubject"`
	FlightReminderBody    string     `json:"flightReminderBody"`
	BreakoutPhase         string     `json:"breakoutPhase"` // breakout planning phase, "off" = feature hidden; set via the breakouts API (breakouts.go)
	ImageURL              string     `json:"imageUrl"`      // "" when no image; carries a ?v=<etag> cache-buster
	IsPast                bool       `json:"isPast"`
	Days                  []EventDay `json:"days"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`
}

type eventReq struct {
	Slug                    string `json:"slug"`
	Name                    string `json:"name"`
	Country                 string `json:"country"`
	City                    string `json:"city"`
	HotelName               string `json:"hotelName"`
	HotelAddress            string `json:"hotelAddress"`
	HotelLink               string `json:"hotelLink"`
	Timezone                string `json:"timezone"`
	StartDate               string `json:"startDate"`
	EndDate                 string `json:"endDate"`
	SubmissionDeadlineLocal string `json:"submissionDeadlineLocal"`
	ReminderDaysBefore      int    `json:"reminderDaysBefore"`
	WeeklyReminders         bool   `json:"weeklyReminders"`
	ReminderHour            int    `json:"reminderHour"`
	DailyActivityEmail      bool   `json:"dailyActivityEmail"`
	// InviteOnly is a pointer so an update that omits it keeps the stored
	// value (COALESCE in the UPDATE) instead of resetting it to false; on
	// create, omitted means false.
	InviteOnly *bool      `json:"inviteOnly"`
	Days       []EventDay `json:"days"` // optional override of day types
}

// validateAndNormalize checks the request and returns the parsed start/end
// dates, the deadline as a UTC instant, and the resolved day list.
func (req *eventReq) validateAndNormalize() (start, end time.Time, deadlineUTC time.Time, days []EventDay, err error) {
	req.Slug = strings.TrimSpace(strings.ToLower(req.Slug))
	req.Name = strings.TrimSpace(req.Name)
	req.Timezone = strings.TrimSpace(req.Timezone)

	if !slugRe.MatchString(req.Slug) {
		return start, end, deadlineUTC, nil, errors.New("slug must be a lowercase slug, 3–64 chars, letters/digits/hyphens, starting and ending alphanumeric")
	}
	if req.Name == "" {
		return start, end, deadlineUTC, nil, errors.New("name is required")
	}
	loc, lerr := loadLocation(req.Timezone)
	if lerr != nil {
		return start, end, deadlineUTC, nil, lerr
	}
	start, err = parseDate(req.StartDate)
	if err != nil {
		return start, end, deadlineUTC, nil, err
	}
	end, err = parseDate(req.EndDate)
	if err != nil {
		return start, end, deadlineUTC, nil, err
	}
	if end.Before(start) {
		return start, end, deadlineUTC, nil, errors.New("endDate must be on or after startDate")
	}
	deadlineUTC, err = parseLocalDateTimeInZone(req.SubmissionDeadlineLocal, loc)
	if err != nil {
		return start, end, deadlineUTC, nil, err
	}
	if req.ReminderDaysBefore < 0 {
		return start, end, deadlineUTC, nil, errors.New("reminderDaysBefore must be >= 0")
	}
	if req.ReminderHour < 0 || req.ReminderHour > 23 {
		return start, end, deadlineUTC, nil, errors.New("reminderHour must be 0–23")
	}
	days = resolveDays(start, end, req.Days)
	return start, end, deadlineUTC, days, nil
}

// resolveDays builds the typed day list for [start, end]. Defaults: first and
// last day are "travel", the rest "event". Any override whose date falls in the
// range and names a valid type wins.
func resolveDays(start, end time.Time, overrides []EventDay) []EventDay {
	ov := make(map[string]string, len(overrides))
	for _, d := range overrides {
		if d.Type == "travel" || d.Type == "event" {
			ov[d.Date] = d.Type
		}
	}
	var days []EventDay
	dates := []time.Time{}
	eachDay(start, end, func(d time.Time) { dates = append(dates, d) })
	for i, d := range dates {
		key := d.Format(dateLayout)
		typ := "event"
		if i == 0 || i == len(dates)-1 {
			typ = "travel"
		}
		if o, ok := ov[key]; ok {
			typ = o
		}
		days = append(days, EventDay{Date: key, Type: typ})
	}
	return days
}

// eventImageURL builds the public image URL for an event, or "" when the event
// has no image. The ?v=<etag> query param lets the browser cache aggressively
// yet still pick up a replaced image immediately (the URL changes with content).
func eventImageURL(slug string, etag sql.NullString) string {
	if !etag.Valid || etag.String == "" {
		return ""
	}
	return "/api/events/" + slug + "/image?v=" + etag.String
}

// --- handlers --------------------------------------------------------------

func (a *App) handleListEvents(w http.ResponseWriter, r *http.Request) {
	scope := r.URL.Query().Get("scope")
	if scope == "" {
		scope = "current"
	}
	rows, err := a.DB.QueryContext(r.Context(),
		`SELECT id, slug, name, country, city, timezone, start_date, end_date,
		        submission_deadline, created_at
		   FROM events ORDER BY start_date DESC`)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer rows.Close()
	now := time.Now()
	current := []Event{}
	past := []Event{}
	for rows.Next() {
		var e Event
		var start, end, deadline time.Time
		if err := rows.Scan(&e.ID, &e.Slug, &e.Name, &e.Country, &e.City, &e.Timezone,
			&start, &end, &deadline, &e.CreatedAt); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
		e.StartDate = start.Format(dateLayout)
		e.EndDate = end.Format(dateLayout)
		e.SubmissionDeadline = deadline.UTC()
		loc, lerr := loadLocation(e.Timezone)
		if lerr != nil {
			loc = time.UTC
		}
		e.IsPast = isEventPast(end, loc, now)
		if e.IsPast {
			past = append(past, e)
		} else {
			current = append(current, e)
		}
	}
	if err := rows.Err(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	switch scope {
	case "past":
		writeJSON(w, http.StatusOK, past)
	case "all":
		writeJSON(w, http.StatusOK, append(current, past...))
	default:
		writeJSON(w, http.StatusOK, current)
	}
}

func (a *App) handleCreateEvent(w http.ResponseWriter, r *http.Request) {
	var req eventReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	start, end, deadlineUTC, days, verr := req.validateAndNormalize()
	if verr != nil {
		writeErr(w, http.StatusBadRequest, verr.Error())
		return
	}
	user := currentUser(r)

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()

	var id string
	err = tx.QueryRowContext(r.Context(),
		`INSERT INTO events (slug, name, country, city, hotel_name, hotel_address, hotel_link, timezone,
		        start_date, end_date, submission_deadline, reminder_days_before,
		        weekly_reminders, reminder_hour, daily_activity_email, created_by, invite_only)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,COALESCE($17::boolean, false)) RETURNING id`,
		req.Slug, req.Name, req.Country, req.City, req.HotelName, req.HotelAddress, req.HotelLink, req.Timezone,
		start, end, deadlineUTC, req.ReminderDaysBefore, req.WeeklyReminders, req.ReminderHour,
		req.DailyActivityEmail, user.ID, req.InviteOnly).Scan(&id)
	if err != nil {
		metrics.EventMutationsTotal.WithLabelValues("create", "error").Inc()
		if isUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "an event with that slug already exists")
			return
		}
		serverErr(w, r, err, "db error")
		return
	}
	if err := insertDays(r.Context(), tx, id, days); err != nil {
		metrics.EventMutationsTotal.WithLabelValues("create", "error").Inc()
		serverErr(w, r, err, "db error")
		return
	}
	// Everyone in the company is an attendee by default: snapshot every existing
	// user onto the new event. Later-joining users are added by addUserToOpenEvents
	// when their account is created; removal stays an explicit per-person action.
	if err := seedAllUsersAsAttendees(r.Context(), tx, id); err != nil {
		metrics.EventMutationsTotal.WithLabelValues("create", "error").Inc()
		serverErr(w, r, err, "db error")
		return
	}
	if err := tx.Commit(); err != nil {
		metrics.EventMutationsTotal.WithLabelValues("create", "error").Inc()
		serverErr(w, r, err, "db error")
		return
	}
	metrics.EventMutationsTotal.WithLabelValues("create", "success").Inc()

	e, err := a.Store.loadEventByColumn(r.Context(), "id", id, time.Now())
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (a *App) handleGetEvent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	e, err := a.Store.loadEventByColumn(r.Context(), "id", id, time.Now())
	if err == sql.ErrNoRows {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (a *App) handleUpdateEvent(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var req eventReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	start, end, deadlineUTC, days, verr := req.validateAndNormalize()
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

	res, err := tx.ExecContext(r.Context(),
		`UPDATE events SET slug=$1, name=$2, country=$3, city=$4, hotel_name=$5, hotel_address=$6,
		        hotel_link=$7, timezone=$8, start_date=$9, end_date=$10, submission_deadline=$11,
		        reminder_days_before=$12, weekly_reminders=$13, reminder_hour=$14,
		        daily_activity_email=$15, invite_only=COALESCE($17::boolean, invite_only), updated_at=now()
		   WHERE id=$16`,
		req.Slug, req.Name, req.Country, req.City, req.HotelName, req.HotelAddress, req.HotelLink, req.Timezone,
		start, end, deadlineUTC, req.ReminderDaysBefore, req.WeeklyReminders, req.ReminderHour,
		req.DailyActivityEmail, id, req.InviteOnly)
	if err != nil {
		metrics.EventMutationsTotal.WithLabelValues("update", "error").Inc()
		if isUniqueViolation(err) {
			writeErr(w, http.StatusConflict, "an event with that slug already exists")
			return
		}
		serverErr(w, r, err, "db error")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	// Replace the day list (range or types may have changed).
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM event_days WHERE event_id = $1`, id); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if err := insertDays(r.Context(), tx, id, days); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if err := tx.Commit(); err != nil {
		metrics.EventMutationsTotal.WithLabelValues("update", "error").Inc()
		serverErr(w, r, err, "db error")
		return
	}
	metrics.EventMutationsTotal.WithLabelValues("update", "success").Inc()

	e, err := a.Store.loadEventByColumn(r.Context(), "id", id, time.Now())
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// handleGetEventBySlug is the attendee-facing event read (the shareable URL).
func (a *App) handleGetEventBySlug(w http.ResponseWriter, r *http.Request) {
	slug := strings.ToLower(chi.URLParam(r, "slug"))
	e, err := a.Store.loadEventByColumn(r.Context(), "slug", slug, time.Now())
	if err == sql.ErrNoRows {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	writeJSON(w, http.StatusOK, e)
}

// ActiveEvent is a current (non-past) event annotated with the caller's own RSVP
// state. It drives the prominent "upcoming offsite" card every signed-in user
// sees right after login. Only events the caller may see are returned: admins
// see all; everyone else sees the events whose attendee list they are on
// (see canSeeEvent).
type ActiveEvent struct {
	Event
	HasSubmitted bool   `json:"hasSubmitted"`
	MyAttending  string `json:"myAttending"` // "yes" | "no" | "not_sure", or "" when not yet submitted
}

// handleListCurrentEvents returns the current (non-past) events the caller may
// see, soonest first, each annotated with the caller's RSVP state.
func (a *App) handleListCurrentEvents(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	rows, err := a.DB.QueryContext(r.Context(),
		`SELECT e.id, e.slug, e.name, e.country, e.city, e.hotel_name, e.hotel_address, e.hotel_link,
		        e.timezone, e.start_date, e.end_date, e.submission_deadline, s.attending, i.etag
		   FROM events e
		   LEFT JOIN submissions s ON s.event_id = e.id AND s.user_id = $1
		   LEFT JOIN event_images i ON i.event_id = e.id
		  WHERE `+eventVisibleSQL("e.id", "$1", "$2")+`
		  ORDER BY e.start_date ASC`, user.ID, user.IsAdmin)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer rows.Close()
	now := time.Now()
	out := []ActiveEvent{}
	for rows.Next() {
		var ae ActiveEvent
		var start, end, deadline time.Time
		var attending, imageEtag sql.NullString
		if err := rows.Scan(&ae.ID, &ae.Slug, &ae.Name, &ae.Country, &ae.City,
			&ae.HotelName, &ae.HotelAddress, &ae.HotelLink, &ae.Timezone,
			&start, &end, &deadline, &attending, &imageEtag); err != nil {
			serverErr(w, r, err, "db error")
			return
		}
		ae.ImageURL = eventImageURL(ae.Slug, imageEtag)
		loc, lerr := loadLocation(ae.Timezone)
		if lerr != nil {
			loc = time.UTC
		}
		if isEventPast(end, loc, now) {
			continue
		}
		ae.StartDate = start.Format(dateLayout)
		ae.EndDate = end.Format(dateLayout)
		ae.SubmissionDeadline = deadline.UTC()
		ae.SubmissionDeadlineLocal = formatLocalDateTime(deadline, loc)
		ae.IsPast = false
		ae.Days = []EventDay{}
		if attending.Valid {
			ae.HasSubmitted = true
			ae.MyAttending = attending.String
		}
		out = append(out, ae)
	}
	if err := rows.Err(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func insertDays(ctx context.Context, tx *sql.Tx, eventID string, days []EventDay) error {
	for _, d := range days {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO event_days (event_id, day_date, day_type) VALUES ($1, $2, $3)`,
			eventID, d.Date, d.Type); err != nil {
			return err
		}
	}
	return nil
}

// isUniqueViolation reports whether err is a Postgres unique-constraint
// violation (SQLSTATE 23505), surfaced through pgx's error string.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "23505") || strings.Contains(s, "duplicate key")
}
