// Package store keeps accounts and transactions in a local SQLite file.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type Account struct {
	ID          string
	Name        string
	Institution string
	Currency    string
	Balance     int64 // cents
	Available   int64 // cents
	BalanceDate time.Time
}

type Transaction struct {
	ID          string
	AccountID   string
	Posted      time.Time
	Amount      int64 // cents, negative = outflow
	Description string
	Category    string
	// Set by enrich.Prepare before saving.
	Merchant       string
	MerchantKey    string
	CategorySource string // "rules", "claude" or "user"
}

type CategorySpend struct {
	Category string
	Spent    int64 // positive cents
	Count    int
}

type Summary struct {
	Month      string
	Income     int64
	Spent      int64
	Categories []CategorySpend
}

type Store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id           TEXT PRIMARY KEY,
	name         TEXT NOT NULL,
	institution  TEXT NOT NULL DEFAULT '',
	currency     TEXT NOT NULL DEFAULT 'USD',
	balance      INTEGER NOT NULL DEFAULT 0,
	available    INTEGER NOT NULL DEFAULT 0,
	balance_date INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS transactions (
	id          TEXT PRIMARY KEY,
	account_id  TEXT NOT NULL,
	posted      INTEGER NOT NULL,
	amount      INTEGER NOT NULL,
	description TEXT NOT NULL,
	category    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS transactions_posted ON transactions(posted);
-- One row per normalized description: the LLM cache and your corrections.
CREATE TABLE IF NOT EXISTS merchants (
	key        TEXT PRIMARY KEY,
	merchant   TEXT NOT NULL,
	category   TEXT NOT NULL,
	confidence REAL NOT NULL DEFAULT 1,
	source     TEXT NOT NULL,          -- "claude" or "user"
	version    INTEGER NOT NULL DEFAULT 0,
	sample     TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS budgets (
	category TEXT PRIMARY KEY,
	cap      INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS goals (
	id          INTEGER PRIMARY KEY,
	name        TEXT NOT NULL,
	target      INTEGER NOT NULL,
	saved       INTEGER NOT NULL DEFAULT 0,
	account_id  TEXT NOT NULL DEFAULT '',
	target_date TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS sessions (
	hash      TEXT PRIMARY KEY,
	created   INTEGER NOT NULL,
	last_seen INTEGER NOT NULL
);`

func Open(path string) (*Store, error) {
	// Create the file ourselves so only this user can read it; SQLite gives
	// its -wal and -shm files the same permissions.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	f.Close()
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, fmt.Errorf("restrict database permissions: %w", err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	// SQLite allows one writer; a single connection avoids SQLITE_BUSY.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{db: db}, nil
}

// migrate adds columns that databases from older versions lack.
func migrate(db *sql.DB) error {
	have := map[string]bool{}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('transactions')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		have[n] = true
	}
	rows.Close()
	for _, col := range []string{
		`merchant TEXT NOT NULL DEFAULT ''`,
		`mkey TEXT NOT NULL DEFAULT ''`,
		`category_source TEXT NOT NULL DEFAULT 'rules'`,
	} {
		if name := strings.Fields(col)[0]; !have[name] {
			if _, err := db.Exec(`ALTER TABLE transactions ADD COLUMN ` + col); err != nil {
				return err
			}
		}
	}
	_, err = db.Exec(`CREATE INDEX IF NOT EXISTS transactions_mkey ON transactions(mkey)`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value)
	return err
}

// Save upserts accounts and transactions in one transaction.
func (s *Store) Save(ctx context.Context, accounts []Account, txns []Transaction) error {
	return s.write(ctx, false, accounts, txns)
}

// Replace swaps every stored account and transaction for the given ones.
func (s *Store) Replace(ctx context.Context, accounts []Account, txns []Transaction) error {
	return s.write(ctx, true, accounts, txns)
}

func (s *Store) write(ctx context.Context, replace bool, accounts []Account, txns []Transaction) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if replace {
		for _, q := range []string{`DELETE FROM transactions`, `DELETE FROM accounts`} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	for _, a := range accounts {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO accounts(id, name, institution, currency, balance, available, balance_date)
			VALUES(?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET name = excluded.name, institution = excluded.institution,
				currency = excluded.currency, balance = excluded.balance,
				available = excluded.available, balance_date = excluded.balance_date`,
			a.ID, a.Name, a.Institution, a.Currency, a.Balance, a.Available, a.BalanceDate.Unix()); err != nil {
			return fmt.Errorf("save account %s: %w", a.ID, err)
		}
	}
	for _, t := range txns {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO transactions(id, account_id, posted, amount, description, category, merchant, mkey, category_source)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET account_id = excluded.account_id, posted = excluded.posted,
				amount = excluded.amount, description = excluded.description, category = excluded.category,
				merchant = excluded.merchant, mkey = excluded.mkey, category_source = excluded.category_source`,
			t.ID, t.AccountID, t.Posted.Unix(), t.Amount, t.Description, t.Category,
			t.Merchant, t.MerchantKey, orDefault(t.CategorySource, "rules")); err != nil {
			return fmt.Errorf("save transaction %s: %w", t.ID, err)
		}
	}
	// Saving resets labels to the rule-based ones; put cached and corrected
	// labels back so a sync never undoes them.
	if _, err := applyMerchants(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Counts(ctx context.Context) (accounts, txns int, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT (SELECT COUNT(*) FROM accounts), (SELECT COUNT(*) FROM transactions)`).Scan(&accounts, &txns)
	return
}

func (s *Store) Accounts(ctx context.Context) ([]Account, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, institution, currency, balance, available, balance_date FROM accounts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		var ts int64
		if err := rows.Scan(&a.ID, &a.Name, &a.Institution, &a.Currency, &a.Balance, &a.Available, &ts); err != nil {
			return nil, err
		}
		a.BalanceDate = time.Unix(ts, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}

type TxnFilter struct {
	Since     time.Time
	Until     time.Time // zero = no upper bound
	AccountID string
	Category  string
	Query     string // text to find in the merchant or raw description
	Limit     int    // 0 = no limit
	Offset    int    // only with Limit
}

func (s *Store) Transactions(ctx context.Context, f TxnFilter) ([]Transaction, error) {
	q := `SELECT id, account_id, posted, amount, description, category, merchant, mkey, category_source
		FROM transactions WHERE posted >= ?`
	args := []any{f.Since.Unix()}
	if !f.Until.IsZero() {
		q += ` AND posted < ?`
		args = append(args, f.Until.Unix())
	}
	if f.AccountID != "" {
		q += ` AND account_id = ?`
		args = append(args, f.AccountID)
	}
	if f.Category != "" {
		q += ` AND lower(category) = ?`
		args = append(args, strings.ToLower(f.Category))
	}
	if f.Query != "" {
		q += ` AND instr(lower(merchant || ' ' || description), lower(?)) > 0`
		args = append(args, f.Query)
	}
	q += ` ORDER BY posted DESC, id`
	if f.Limit > 0 {
		q += ` LIMIT ? OFFSET ?`
		args = append(args, f.Limit, f.Offset)
	}

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Transaction
	for rows.Next() {
		var t Transaction
		var ts int64
		if err := rows.Scan(&t.ID, &t.AccountID, &ts, &t.Amount, &t.Description, &t.Category,
			&t.Merchant, &t.MerchantKey, &t.CategorySource); err != nil {
			return nil, err
		}
		t.Posted = time.Unix(ts, 0)
		out = append(out, t)
	}
	return out, rows.Err()
}

// MonthSummary totals one calendar month (in loc). Transfers are excluded
// from both income and spending. Money back in a spending category is a
// refund: it lowers that category instead of counting as income.
func (s *Store) MonthSummary(ctx context.Context, month time.Time, loc *time.Location) (Summary, error) {
	start := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, loc)
	end := start.AddDate(0, 1, 0)
	txns, err := s.Transactions(ctx, TxnFilter{Since: start, Until: end})
	if err != nil {
		return Summary{}, err
	}

	sum := Summary{Month: start.Format("2006-01")}
	byCat := map[string]*CategorySpend{}
	for _, t := range txns {
		if t.Category == "Transfer" {
			continue
		}
		if t.Amount > 0 && t.Category == "Income" {
			sum.Income += t.Amount
			continue
		}
		sum.Spent += -t.Amount
		c := byCat[t.Category]
		if c == nil {
			c = &CategorySpend{Category: t.Category}
			byCat[t.Category] = c
		}
		c.Spent += -t.Amount
		c.Count++
	}
	for _, c := range byCat {
		sum.Categories = append(sum.Categories, *c)
	}
	sort.Slice(sum.Categories, func(i, j int) bool {
		a, b := sum.Categories[i], sum.Categories[j]
		if a.Spent != b.Spent {
			return a.Spent > b.Spent
		}
		return a.Category < b.Category
	})
	return sum, nil
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
