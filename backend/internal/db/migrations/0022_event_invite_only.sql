-- 0022_event_invite_only: per-event "invite only" switch.
--
-- When true, a user created after the event (first login, CSV/MCP import) is NOT
-- auto-linked onto the event's attendee list (addUserToOpenEvents skips it).
-- Admins add people by hand. Default false keeps the default-everyone model.
--
-- Re-runs on every boot: ADD COLUMN IF NOT EXISTS keeps it idempotent.
ALTER TABLE events ADD COLUMN IF NOT EXISTS invite_only BOOLEAN NOT NULL DEFAULT false;
