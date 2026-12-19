-- Schema shared by the D1 and PostgreSQL backends.
--
-- d1.sql and pg.sql stay byte-identical on purpose: every statement here is in
-- the intersection of SQLite and PostgreSQL, so the same DDL creates the same
-- database on either backend and the service can be pointed at either without a
-- migration fork. Provider-specific syntax belongs nowhere in this file.
CREATE TABLE IF NOT EXISTS lawyers (
  id TEXT PRIMARY KEY NOT NULL,
  name TEXT NOT NULL,
  firm_id TEXT NOT NULL,
  title TEXT NOT NULL DEFAULT '',
  enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
  sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS appointments (
  id TEXT PRIMARY KEY NOT NULL,
  lawyer_id TEXT NOT NULL REFERENCES lawyers(id),
  user_id TEXT NOT NULL,
  start_ms BIGINT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('confirmed','cancelled')),
  mode TEXT NOT NULL CHECK(mode IN ('onsite','online')),
  idem_key TEXT NOT NULL,
  payload_hash TEXT NOT NULL,
  contact_name TEXT NOT NULL DEFAULT '',
  contact_phone TEXT NOT NULL DEFAULT '',
  note TEXT NOT NULL DEFAULT '',
  created_ms BIGINT NOT NULL,
  updated_ms BIGINT NOT NULL,
  UNIQUE(user_id, idem_key)
);

-- One held slot per lawyer per start time. Partial, so a cancelled row frees
-- the slot again. The ON CONFLICT clause in internal/store/repository.go infers
-- this exact predicate: changing the predicate here means changing it there.
CREATE UNIQUE INDEX IF NOT EXISTS uq_lawyer_active
ON appointments(lawyer_id, start_ms)
WHERE status = 'confirmed';

CREATE TABLE IF NOT EXISTS audit_events (
  event_id TEXT PRIMARY KEY NOT NULL,
  appointment_id TEXT NOT NULL REFERENCES appointments(id),
  kind TEXT NOT NULL,
  created_ms BIGINT NOT NULL
);

