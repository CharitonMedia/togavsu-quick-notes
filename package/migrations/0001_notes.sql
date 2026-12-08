-- One row per note. user_id is the Togavsu user who owns the note; the module shows a
-- person only their own notes. Times are Unix microseconds.
CREATE TABLE sticky_notes (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  body TEXT NOT NULL CHECK (body <> ''),
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL
);

CREATE INDEX sticky_notes_by_user ON sticky_notes (user_id, created_at);
