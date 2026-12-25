package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// MinConfidence is the lowest model confidence whose category is trusted
// over the keyword rules. Below it only the cleaned merchant name is used.
const MinConfidence = 0.5

// Label is one merchants row: what a normalized description means.
type Label struct {
	Key        string
	Merchant   string
	Category   string
	Confidence float64
	Source     string // "claude" or "user"
	Version    int
	Sample     string // a masked example description, for prompts
}

// PendingKey is a normalized description that still needs a label, with
// one recent transaction to show the model.
type PendingKey struct {
	Key         string
	Description string
	Amount      int64
	Count       int
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// applyMerchants copies labels onto matching transactions and reports how
// many rows changed.
func applyMerchants(ctx context.Context, db execer) (int64, error) {
	res, err := db.ExecContext(ctx, `
		UPDATE transactions SET
			merchant = m.merchant,
			category = CASE WHEN m.source = 'user' OR m.confidence >= ?1 THEN m.category ELSE transactions.category END,
			category_source = CASE WHEN m.source = 'user' THEN 'user'
				WHEN m.confidence >= ?1 THEN m.source ELSE 'rules' END
		FROM merchants m
		WHERE m.key = transactions.mkey
		  AND (transactions.merchant != m.merchant
		    OR transactions.category_source != CASE WHEN m.source = 'user' THEN 'user'
				WHEN m.confidence >= ?1 THEN m.source ELSE 'rules' END
		    OR ((m.source = 'user' OR m.confidence >= ?1) AND transactions.category != m.category))`,
		MinConfidence)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ApplyMerchants copies every stored label onto its transactions.
func (s *Store) ApplyMerchants(ctx context.Context) (int64, error) {
	return applyMerchants(ctx, s.db)
}

// PendingKeys lists normalized descriptions with no label, or with a model
// label older than version. With redo, every non-user label counts as stale.
// Most frequent first, so a capped run covers the most transactions.
func (s *Store) PendingKeys(ctx context.Context, version int, redo bool, limit int) ([]PendingKey, int, error) {
	where, args := `m.key IS NULL OR (m.source = 'claude' AND m.version < ?)`, []any{version}
	if redo {
		where, args = `m.key IS NULL OR m.source != 'user'`, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.mkey, t.description, t.amount, COUNT(*) AS n, MAX(t.posted)
		FROM transactions t LEFT JOIN merchants m ON m.key = t.mkey
		WHERE t.mkey != '' AND (`+where+`)
		GROUP BY t.mkey
		ORDER BY n DESC, t.mkey`, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []PendingKey
	total := 0
	for rows.Next() {
		var p PendingKey
		var posted int64
		if err := rows.Scan(&p.Key, &p.Description, &p.Amount, &p.Count, &posted); err != nil {
			return nil, 0, err
		}
		total++
		if limit <= 0 || len(out) < limit {
			out = append(out, p)
		}
	}
	return out, total, rows.Err()
}

// SaveLabels upserts model labels, never overwriting a user correction.
func (s *Store) SaveLabels(ctx context.Context, labels []Label) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	for _, l := range labels {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO merchants(key, merchant, category, confidence, source, version, sample, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET merchant = excluded.merchant, category = excluded.category,
				confidence = excluded.confidence, source = excluded.source, version = excluded.version,
				sample = excluded.sample, updated_at = excluded.updated_at
			WHERE merchants.source != 'user' OR excluded.source = 'user'`,
			l.Key, l.Merchant, l.Category, l.Confidence, l.Source, l.Version, l.Sample, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MerchantKey is one normalized description behind a merchant name.
type MerchantKey struct {
	Key         string
	Merchant    string // current display name
	Description string // a raw example
	Count       int
}

// KeysForMerchant finds the normalized descriptions behind a merchant name,
// matching the cleaned name or any of the given keys.
func (s *Store) KeysForMerchant(ctx context.Context, name string, keys ...string) ([]MerchantKey, error) {
	q := `SELECT mkey, MAX(merchant), MAX(description), COUNT(*) FROM transactions
		WHERE mkey != '' AND (lower(merchant) = lower(?)`
	args := []any{strings.TrimSpace(name)}
	for _, k := range keys {
		q += ` OR mkey = ?`
		args = append(args, k)
	}
	q += `) GROUP BY mkey`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MerchantKey
	for rows.Next() {
		var k MerchantKey
		if err := rows.Scan(&k.Key, &k.Merchant, &k.Description, &k.Count); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// UserLabels returns your most recent corrections, used as examples.
func (s *Store) UserLabels(ctx context.Context, limit int) ([]Label, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT key, merchant, category, sample FROM merchants
		WHERE source = 'user' AND sample != '' ORDER BY updated_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Label
	for rows.Next() {
		l := Label{Source: "user"}
		if err := rows.Scan(&l.Key, &l.Merchant, &l.Category, &l.Sample); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LabeledCount counts transactions whose category came from Claude or you.
func (s *Store) LabeledCount(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM transactions WHERE category_source IN ('claude', 'user')`).Scan(&n)
	return n, err
}
