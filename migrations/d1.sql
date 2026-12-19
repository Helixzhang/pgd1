-- Shared minimal schema for D1 (SQLite) and PostgreSQL.
CREATE TABLE IF NOT EXISTS control (
  k TEXT PRIMARY KEY NOT NULL, v TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS lawyers (
  id TEXT PRIMARY KEY NOT NULL, name TEXT NOT NULL,
  firm_id TEXT NOT NULL, enabled INTEGER NOT NULL CHECK(enabled IN (0,1))
);
CREATE TABLE IF NOT EXISTS appointments (
  id TEXT PRIMARY KEY NOT NULL,
  lawyer_id TEXT NOT NULL REFERENCES lawyers(id),
  user_id TEXT NOT NULL,
  start_ms BIGINT NOT NULL,
  status TEXT NOT NULL CHECK(status IN ('pending','confirmed','cancelled')),
  idem_key TEXT NOT NULL,
  payload_hash TEXT NOT NULL,
  UNIQUE(user_id, idem_key)
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_lawyer_active
ON appointments(lawyer_id, start_ms)
WHERE status IN ('pending','confirmed');
CREATE TABLE IF NOT EXISTS audit_events (
  event_id TEXT PRIMARY KEY NOT NULL,
  appointment_id TEXT NOT NULL REFERENCES appointments(id),
  kind TEXT NOT NULL
);
