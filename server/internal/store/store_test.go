package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMonthSummaryTreatsRefundsAsLessSpending(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("database mode is %v; want 0600", fi.Mode().Perm())
	}

	day := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	err = st.Save(context.Background(), nil, []Transaction{
		{ID: "1", Posted: day, Amount: -10000, Category: "Shopping"},
		{ID: "2", Posted: day, Amount: 4000, Category: "Shopping"},
		{ID: "3", Posted: day, Amount: 200000, Category: "Income"},
		{ID: "4", Posted: day, Amount: 50000, Category: "Transfer"},
	})
	if err != nil {
		t.Fatal(err)
	}
	sum, err := st.MonthSummary(context.Background(), day, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Income != 200000 || sum.Spent != 6000 {
		t.Errorf("income %d, spent %d; want 200000 and 6000", sum.Income, sum.Spent)
	}
}
