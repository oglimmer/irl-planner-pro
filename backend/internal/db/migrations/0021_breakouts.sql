-- 0021_breakouts: breakout-session planning for an event (DESIGN.md §18).
--
-- The planning runs in phases that the organizers move by hand:
--   off → proposals → review → interest → scheduling → published
-- Rooms are deliberately not modelled; a slot is a time window only.
--
-- Idempotent (every migration re-runs on every boot): ADD COLUMN IF NOT EXISTS
-- and CREATE TABLE IF NOT EXISTS only. No backfill — a re-running backfill would
-- resurrect rows an organizer removed (same rule as event_attendees, 0010).

-- breakout_phase is the current planning phase. breakout_open_proposals selects
-- who may propose topics in the "proposals" phase: true = every signed-in user,
-- false = the organizers only.
ALTER TABLE events ADD COLUMN IF NOT EXISTS breakout_phase TEXT NOT NULL DEFAULT 'off'
    CHECK (breakout_phase IN ('off','proposals','review','interest','scheduling','published'));
ALTER TABLE events ADD COLUMN IF NOT EXISTS breakout_open_proposals BOOLEAN NOT NULL DEFAULT true;

-- Per-event breakout organizers. Admins are always organizers and need no row;
-- a row here grants the organizer powers to a non-admin for this one event.
CREATE TABLE IF NOT EXISTS breakout_organizers (
    event_id   UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, user_id)
);

-- A time window on one event day. slot_date is an event-local calendar date and
-- start_time / end_time are event-local wall-clock "HH:MM" strings, so no zone
-- conversion is involved (same convention as the other DATE columns, §6.3).
CREATE TABLE IF NOT EXISTS breakout_slots (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id   UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    slot_date  DATE NOT NULL,
    start_time TEXT NOT NULL,
    end_time   TEXT NOT NULL,
    label      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS breakout_slots_event_idx ON breakout_slots (event_id);

-- One proposed / approved / rejected session topic.
--   access: 'open'     — anyone who states interest is in (self invite)
--           'approval' — interest needs an organizer's approval
--           'assigned' — organizers put people in; no self-stated interest
-- slot_id is NULL until the organizers schedule the session.
CREATE TABLE IF NOT EXISTS breakout_sessions (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id    UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    title       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    access      TEXT NOT NULL DEFAULT 'open' CHECK (access IN ('open','approval','assigned')),
    status      TEXT NOT NULL DEFAULT 'proposed' CHECK (status IN ('proposed','approved','rejected')),
    slot_id     UUID REFERENCES breakout_slots(id) ON DELETE SET NULL,
    proposed_by UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS breakout_sessions_event_idx ON breakout_sessions (event_id);

-- One row per (session, person) that has any relation to the session. The three
-- columns are written by different actors and are independent of each other:
--   role     — set with the session: 'driver' (runs it), 'needed' (must be in the
--              room), 'suggested' (the proposer thinks they are interested)
--   interest — the person's own answer in the "interest" phase:
--              'must' (need to be there), 'want' (would like to), 'curious'
--   decision — an organizer's final call: 'approved' | 'declined'
-- '' means "not set". A row with all three empty is deleted by the writers.
CREATE TABLE IF NOT EXISTS breakout_session_people (
    session_id UUID NOT NULL REFERENCES breakout_sessions(id) ON DELETE CASCADE,
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL DEFAULT '' CHECK (role IN ('','driver','needed','suggested')),
    interest   TEXT NOT NULL DEFAULT '' CHECK (interest IN ('','must','want','curious')),
    decision   TEXT NOT NULL DEFAULT '' CHECK (decision IN ('','approved','declined')),
    PRIMARY KEY (session_id, user_id)
);
