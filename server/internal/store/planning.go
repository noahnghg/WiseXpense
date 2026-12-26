package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Budget is a monthly spending cap for one category.
type Budget struct {
	Category string
	Cap      int64 // cents
}

// Goal is something being saved for. With AccountID set, progress follows
// that account's balance; otherwise Saved is kept by hand.
type Goal struct {
	ID         int64
	Name       string
	Target     int64 // cents
	Saved      int64 // cents
	AccountID  string
	TargetDate string // "2006-01-02", or empty
}

func (s *Store) Budgets(ctx context.Context) ([]Budget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT category, cap FROM budgets ORDER BY cap DESC, category`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Budget
	for rows.Next() {
		var b Budget
		if err := rows.Scan(&b.Category, &b.Cap); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// SetBudget saves a category's cap. Zero removes the budget.
func (s *Store) SetBudget(ctx context.Context, b Budget) error {
	if b.Cap <= 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM budgets WHERE category = ?`, b.Category)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO budgets(category, cap) VALUES(?, ?) ON CONFLICT(category) DO UPDATE SET cap = excluded.cap`,
		b.Category, b.Cap)
	return err
}

func (s *Store) Goals(ctx context.Context) ([]Goal, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, target, saved, account_id, target_date FROM goals ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Goal
	for rows.Next() {
		var g Goal
		if err := rows.Scan(&g.ID, &g.Name, &g.Target, &g.Saved, &g.AccountID, &g.TargetDate); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SaveGoal inserts a goal (ID 0) or updates an existing one. It reports
// false when the goal to update does not exist.
func (s *Store) SaveGoal(ctx context.Context, g Goal) (bool, error) {
	if g.ID == 0 {
		_, err := s.db.ExecContext(ctx,
			`INSERT INTO goals(name, target, saved, account_id, target_date) VALUES(?, ?, ?, ?, ?)`,
			g.Name, g.Target, g.Saved, g.AccountID, g.TargetDate)
		return err == nil, err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE goals SET name = ?, target = ?, saved = ?, account_id = ?, target_date = ? WHERE id = ?`,
		g.Name, g.Target, g.Saved, g.AccountID, g.TargetDate, g.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

func (s *Store) DeleteGoal(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM goals WHERE id = ?`, id)
	return err
}

func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// --- web sessions: only a keyed hash of each cookie is stored ---

func (s *Store) CreateSession(ctx context.Context, hash string, now time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions(hash, created, last_seen) VALUES(?, ?, ?)`, hash, now.Unix(), now.Unix())
	return err
}

// Session returns when a session was created and last used.
func (s *Store) Session(ctx context.Context, hash string) (created, lastSeen time.Time, ok bool, err error) {
	var c, l int64
	err = s.db.QueryRowContext(ctx, `SELECT created, last_seen FROM sessions WHERE hash = ?`, hash).Scan(&c, &l)
	if errors.Is(err, sql.ErrNoRows) {
		return created, lastSeen, false, nil
	}
	return time.Unix(c, 0), time.Unix(l, 0), err == nil, err
}

func (s *Store) TouchSession(ctx context.Context, hash string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE hash = ?`, now.Unix(), hash)
	return err
}

func (s *Store) DeleteSession(ctx context.Context, hash string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE hash = ?`, hash)
	return err
}

// DeleteSessionsBefore drops sessions created before t.
func (s *Store) DeleteSessionsBefore(ctx context.Context, t time.Time) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE created < ?`, t.Unix())
	return err
}

func (s *Store) DeleteAllSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM sessions`)
	return err
}
