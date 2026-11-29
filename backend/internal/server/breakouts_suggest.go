package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
)

// Schedule suggestion (DESIGN.md §18.4).
//
// Placing sessions in slots so that nobody has to be in two places at once is a
// graph-colouring problem: sessions are the nodes, two sessions are linked when
// they share people, slots are the colours. It is NP-hard in general, but an
// offsite has a few dozen sessions at most, so a greedy placement followed by a
// local search is fast and gives a good layout. The result is only a draft: it
// is written to the same slot_id column the organizers edit by hand.

// Pull is how strongly a person is drawn to a session they are in.
const (
	breakoutPullCurious = 1
	breakoutPullWant    = 2
	breakoutPullMust    = 3

	// breakoutHardClashCost is the cost of one person who must be in two
	// sessions of one slot. A soft overlap costs 6 at most, so this is above
	// the sum of soft overlaps of any real event: removing a hard clash always
	// wins.
	breakoutHardClashCost = 1_000_000

	// breakoutSuggestMaxRounds bounds the local search. Each accepted change
	// strictly lowers (cost, balance), so the search ends on its own; the cap
	// only guards against a pathological input.
	breakoutSuggestMaxRounds = 500
)

// breakoutPull rates one person's tie to a session: 0 when they are not in it.
func breakoutPull(p BreakoutPerson) int {
	if p.Attendance == breakoutAttendNo {
		return 0
	}
	if breakoutMustAttend(p) {
		return breakoutPullMust
	}
	if p.Interest == breakoutInterestCurious {
		return breakoutPullCurious
	}
	// Stated "want", or put in by an organizer without a stated interest.
	return breakoutPullWant
}

// breakoutOverlapCost is the cost of one person sitting in two sessions of the
// same slot, given their pull to each.
func breakoutOverlapCost(a, b int) int {
	if a == breakoutPullMust && b == breakoutPullMust {
		return breakoutHardClashCost
	}
	return a * b
}

// suggestBreakoutPlacement returns a slot for every approved session
// (session id → slot id). slotIDs are the event's slots in schedule order.
// With keepPlaced, sessions that already sit in one of the slots stay there and
// only the rest are placed around them. The result is deterministic.
//
// It minimises, in this order: the overlap cost (hard clashes first, then
// softer overlaps weighted by interest), then how unevenly the sessions are
// spread over the slots.
func suggestBreakoutPlacement(sessions []rawBreakoutSession, slotIDs []string, keepPlaced bool) map[string]string {
	out := map[string]string{}
	if len(slotIDs) == 0 {
		return out
	}
	slotIndex := map[string]int{}
	for i, id := range slotIDs {
		slotIndex[id] = i
	}

	var nodes []rawBreakoutSession
	for _, s := range sessions {
		if s.Status == breakoutStatusApproved {
			nodes = append(nodes, s)
		}
	}
	n := len(nodes)
	if n == 0 {
		return out
	}

	// w[i][j] is the cost of sessions i and j sharing a slot.
	pulls := make([]map[string]int, n)
	for i, s := range nodes {
		pulls[i] = map[string]int{}
		for _, p := range s.People {
			if pull := breakoutPull(p); pull > 0 {
				pulls[i][p.ID] = pull
			}
		}
	}
	w := make([][]int, n)
	for i := range w {
		w[i] = make([]int, n)
	}
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			cost := 0
			for user, a := range pulls[i] {
				if b, ok := pulls[j][user]; ok {
					cost += breakoutOverlapCost(a, b)
				}
			}
			w[i][j], w[j][i] = cost, cost
		}
	}

	const unplaced = -1
	slotOf := make([]int, n)
	fixed := make([]bool, n)
	load := make([]int, len(slotIDs))
	for i, s := range nodes {
		slotOf[i] = unplaced
		if idx, ok := slotIndex[s.SlotID]; ok && keepPlaced {
			slotOf[i] = idx
			fixed[i] = true
			load[idx]++
		}
	}

	// costIn is what session i costs in slot s, ignoring session skip.
	costIn := func(i, s, skip int) int {
		cost := 0
		for k := 0; k < n; k++ {
			if k != i && k != skip && slotOf[k] == s {
				cost += w[i][k]
			}
		}
		return cost
	}

	// Greedy: the most entangled session first — it is the hardest to place.
	order := make([]int, 0, n)
	weight := make([]int, n)
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			weight[i] += w[i][j]
		}
		if !fixed[i] {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return weight[order[a]] > weight[order[b]] })
	for _, i := range order {
		best, bestCost := 0, -1
		for s := range slotIDs {
			cost := costIn(i, s, -1)
			if bestCost < 0 || cost < bestCost || (cost == bestCost && load[s] < load[best]) {
				best, bestCost = s, cost
			}
		}
		slotOf[i] = best
		load[best]++
	}

	// Local search: take any single move or swap that lowers the cost, or keeps
	// the cost and spreads the sessions more evenly. Repeat until nothing helps.
	for round := 0; round < breakoutSuggestMaxRounds; round++ {
		improved := false
		for i := 0; i < n && !improved; i++ {
			if fixed[i] {
				continue
			}
			cur := slotOf[i]
			here := costIn(i, cur, -1)
			for s := range slotIDs {
				if s == cur {
					continue
				}
				delta := costIn(i, s, -1) - here
				// Moving from a fuller slot to an emptier one evens the load.
				evens := load[s]+1 < load[cur]
				if delta < 0 || (delta == 0 && evens) {
					load[cur]--
					load[s]++
					slotOf[i] = s
					improved = true
					break
				}
			}
		}
		for i := 0; i < n && !improved; i++ {
			if fixed[i] {
				continue
			}
			for j := i + 1; j < n; j++ {
				if fixed[j] || slotOf[i] == slotOf[j] {
					continue
				}
				si, sj := slotOf[i], slotOf[j]
				delta := costIn(i, sj, j) + costIn(j, si, i) - costIn(i, si, -1) - costIn(j, sj, -1)
				if delta < 0 {
					slotOf[i], slotOf[j] = sj, si
					improved = true
					break
				}
			}
		}
		if !improved {
			break
		}
	}

	for i, s := range nodes {
		out[s.ID] = slotIDs[slotOf[i]]
	}
	return out
}

type breakoutSuggestReq struct {
	// KeepPlaced leaves sessions that already have a slot where they are and
	// places only the others.
	KeepPlaced bool `json:"keepPlaced"`
}

// handleSuggestBreakoutSchedule places the approved sessions in the event's
// slots with suggestBreakoutPlacement and stores the result as the draft
// schedule. Organizers only; they can still move every session afterwards.
func (a *App) handleSuggestBreakoutSchedule(w http.ResponseWriter, r *http.Request) {
	bc, ok := a.organizerContext(w, r)
	if !ok {
		return
	}
	var req breakoutSuggestReq
	// An empty body means the default (place everything anew).
	if r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	slots, err := a.loadBreakoutSlots(r.Context(), bc.EventID)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if len(slots) == 0 {
		writeErr(w, http.StatusConflict, "add time slots first")
		return
	}
	raw, err := a.loadRawBreakoutSessions(r.Context(), bc.EventID)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	slotIDs := make([]string, len(slots))
	for i, s := range slots {
		slotIDs[i] = s.ID
	}
	placement := suggestBreakoutPlacement(raw, slotIDs, req.KeepPlaced)

	tx, err := a.DB.BeginTx(r.Context(), nil)
	if err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	defer tx.Rollback()
	moved := 0
	for _, s := range raw {
		slot, ok := placement[s.ID]
		if !ok || slot == s.SlotID {
			continue
		}
		// The status guard keeps a session that was rejected a moment ago off
		// the schedule.
		res, err := tx.ExecContext(r.Context(),
			`UPDATE breakout_sessions SET slot_id = $1, updated_at = now()
			  WHERE id = $2 AND event_id = $3 AND status = 'approved'`, slot, s.ID, bc.EventID)
		if err != nil {
			serverErr(w, r, err, "db error")
			return
		}
		if n, _ := res.RowsAffected(); n > 0 {
			moved++
		}
	}
	summary := fmt.Sprintf("%s ran the schedule suggestion (%d of %d sessions moved)", bc.User.Email, moved, len(placement))
	if err := a.logBreakout(r.Context(), tx, bc, "", actionBreakoutScheduleSuggested, summary); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	if err := tx.Commit(); err != nil {
		serverErr(w, r, err, "db error")
		return
	}
	a.writeBreakoutState(w, r, bc)
}
