package quicknotes

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// The sticky_notes table lives in the module's own schema (migrations/0001_notes.sql).
// Every query names the owner, so one person never reads, changes, or deletes another's note.

// Note is one sticky note.
type Note struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

var errNoNote = errors.New("no such note")

func newID() string {
	b := make([]byte, idBytes)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func micros(t time.Time) int64 { return t.UTC().UnixMicro() }

func (s *Server) notes(ctx context.Context, user string) ([]Note, error) {
	rows, err := s.c.DB.QueryContext(ctx, `SELECT id, body, created_at, updated_at FROM sticky_notes WHERE user_id = $1 ORDER BY created_at DESC, id`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Note{}
	for rows.Next() {
		var n Note
		var created, updated int64
		if err := rows.Scan(&n.ID, &n.Body, &created, &updated); err != nil {
			return nil, err
		}
		n.CreatedAt, n.UpdatedAt = time.UnixMicro(created).UTC(), time.UnixMicro(updated).UTC()
		out = append(out, n)
	}
	return out, rows.Err()
}

// insert adds a note unless the person already has limit notes. The count and the
// insert run in one transaction, locked per person, so two quick adds can't pass it.
func (s *Server) insert(ctx context.Context, user, body string, limit int) (Note, error) {
	tx, err := s.c.DB.BeginTx(ctx, nil)
	if err != nil {
		return Note{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, user); err != nil {
		return Note{}, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sticky_notes WHERE user_id = $1`, user).Scan(&count); err != nil {
		return Note{}, err
	}
	if count >= limit {
		return Note{}, errFull
	}
	now := s.c.Now().UTC()
	n := Note{ID: newID(), Body: body, CreatedAt: now, UpdatedAt: now}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sticky_notes (id, user_id, body, created_at, updated_at) VALUES ($1, $2, $3, $4, $4)`,
		n.ID, user, body, micros(now)); err != nil {
		return Note{}, err
	}
	return n, tx.Commit()
}

func (s *Server) update(ctx context.Context, user, id, body string) error {
	res, err := s.c.DB.ExecContext(ctx, `UPDATE sticky_notes SET body = $1, updated_at = $2 WHERE id = $3 AND user_id = $4`,
		body, micros(s.c.Now()), id, user)
	return oneRow(res, err)
}

func (s *Server) remove(ctx context.Context, user, id string) error {
	res, err := s.c.DB.ExecContext(ctx, `DELETE FROM sticky_notes WHERE id = $1 AND user_id = $2`, id, user)
	return oneRow(res, err)
}

func oneRow(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != int64(one) {
		return errNoNote
	}
	return nil
}
