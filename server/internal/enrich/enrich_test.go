package enrich

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noahnghg/WiseXpense/server/internal/store"
)

func TestKeyGroupsNoisyVariants(t *testing.T) {
	same := [][]string{
		{"SQ *BLUE BOTTLE COFFEE #0412 SAN FRANCISCO CA", "SQ *BLUE BOTTLE COFFEE #88 SAN FRANCISCO CA", "sq*blue bottle coffee #9 san francisco"},
		{"AMZN Mktp US*2K4L19", "AMZN Mktp US*9Z1X03"},
		{"TRADER JOE'S #552 QPS", "TRADER JOE'S #123 QPS"},
		{"POS PURCHASE WALGREENS #1234 12/03", "WALGREENS #77"},
	}
	for _, group := range same {
		want := Key(group[0], -100)
		for _, d := range group[1:] {
			if got := Key(d, -100); got != want {
				t.Errorf("Key(%q) = %q, want %q (same merchant as %q)", d, got, want, group[0])
			}
		}
	}
	if Key("Refund ACME", 100) == Key("Refund ACME", -100) {
		t.Error("money in and money out must not share a key")
	}
	if Key("Blue Bottle", -1) == Key("Trader Joe's", -1) {
		t.Error("different merchants share a key")
	}
}

func TestMaskHidesDigits(t *testing.T) {
	if got := Mask("CARD 4821 REF 99"); strings.ContainsAny(got, "0123456789") {
		t.Errorf("Mask left digits: %q", got)
	}
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"SQ *BLUE BOTTLE COFFEE #0412 SAN FRANCISCO CA": "Blue Bottle Coffee San Francisco",
		"TRADER JOE'S #552":                             "Trader Joe's",
		"####":                                          "####",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindRecurring(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 9, 1, 9, 0, 0, 0, time.UTC).AddDate(0, 0, n) }
	tx := func(merchant string, d int, cents int64) store.Transaction {
		return store.Transaction{Merchant: merchant, Posted: day(d), Amount: -cents, Category: "Subscriptions"}
	}
	txns := []store.Transaction{
		// Monthly, steady price.
		tx("Netflix", 0, 1649), tx("Netflix", 30, 1649), tx("Netflix", 61, 1649),
		// Monthly bill that varies a little.
		tx("PG&E", 11, 8900), tx("PG&E", 41, 9400), tx("PG&E", 72, 8600),
		// Weekly.
		tx("Gym", 0, 1500), tx("Gym", 7, 1500), tx("Gym", 14, 1500), tx("Gym", 21, 1500),
		// Frequent but irregular amounts: not recurring.
		tx("Amazon", 3, 1500), tx("Amazon", 33, 6400), tx("Amazon", 63, 2300),
		// Irregular timing: not recurring.
		tx("Coffee", 0, 500), tx("Coffee", 2, 500), tx("Coffee", 30, 500),
		// Only two: not enough evidence.
		tx("Disney+", 0, 1399), tx("Disney+", 30, 1399),
	}
	got := map[string]Recurring{}
	for _, r := range FindRecurring(txns) {
		got[r.Merchant] = r
	}
	for _, name := range []string{"Netflix", "PG&E", "Gym"} {
		if _, ok := got[name]; !ok {
			t.Errorf("%s should be recurring", name)
		}
	}
	for _, name := range []string{"Amazon", "Coffee", "Disney+"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s should not be recurring", name)
		}
	}
	if g := got["Gym"]; g.Cadence != Weekly || g.Monthly != 1500*52/12 {
		t.Errorf("Gym = %+v, want weekly at %d/month", g, 1500*52/12)
	}
	if n := got["Netflix"]; n.Cadence != Monthly || !n.NextExpected.After(day(61)) {
		t.Errorf("Netflix = %+v", n)
	}
}

// fakeModel labels everything and records what it was shown.
type fakeModel struct {
	calls    int
	seen     []Item
	examples []Example
	label    func(Item) Result
}

func (f *fakeModel) Classify(_ context.Context, items []Item, ex []Example) ([]Result, error) {
	f.calls++
	f.seen = append(f.seen, items...)
	f.examples = ex
	out := make([]Result, len(items))
	for i, it := range items {
		out[i] = f.label(it)
		out[i].Index = i
	}
	return out, nil
}

func TestEnricherCachesAndRespectsCorrections(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now()
	mk := func(id, desc string, cents int64) store.Transaction {
		tx := store.Transaction{ID: id, AccountID: "a", Posted: now, Amount: cents, Description: desc}
		Prepare(&tx)
		return tx
	}
	txns := []store.Transaction{
		mk("1", "TST* CASA LUPE - SF 412", -6200),
		mk("2", "TST* CASA LUPE - SF 977", -8100),
		mk("3", "SQ *FERRY PLAZA FARMERS MKT", -3100),
	}
	if err := st.Save(ctx, nil, txns); err != nil {
		t.Fatal(err)
	}

	model := &fakeModel{label: func(it Item) Result {
		switch {
		case strings.Contains(it.Description, "CASA LUPE"):
			return Result{Merchant: "Casa Lupe", Category: "Dining", Confidence: 0.9}
		default:
			return Result{Merchant: "Ferry Plaza Farmers Market", Category: "Groceries", Confidence: 0.3}
		}
	}}
	e := New(st, model)

	stats, err := e.Run(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	// Two Casa Lupe rows share one key: two merchants, not three.
	if stats.Labeled != 2 || len(model.seen) != 2 {
		t.Fatalf("labeled %d, model saw %d items; want 2 and 2", stats.Labeled, len(model.seen))
	}
	for _, it := range model.seen {
		if strings.ContainsAny(it.Description, "0123456789") {
			t.Errorf("model saw unmasked digits: %q", it.Description)
		}
	}

	byID := func() map[string]store.Transaction {
		all, err := st.Transactions(ctx, store.TxnFilter{})
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]store.Transaction{}
		for _, tx := range all {
			m[tx.ID] = tx
		}
		return m
	}
	got := byID()
	if g := got["2"]; g.Merchant != "Casa Lupe" || g.Category != "Dining" || g.CategorySource != "claude" {
		t.Errorf("confident label not applied: %+v", g)
	}
	// Low confidence: the name is used, the category stays rule-based.
	if g := got["3"]; g.Merchant != "Ferry Plaza Farmers Market" || g.CategorySource != "rules" || g.Category != "Other" {
		t.Errorf("low-confidence label: %+v", g)
	}

	// A second run with nothing new makes no model call.
	if _, err := e.Run(ctx, false); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Errorf("cached merchants were sent again: %d calls", model.calls)
	}

	// Your correction wins, survives a re-sync and a full relabel, and is
	// shown to the model as an example.
	if n, err := e.Correct(ctx, "Ferry Plaza Farmers Market", "Groceries"); err != nil || n != 1 {
		t.Fatalf("Correct = %d, %v", n, err)
	}
	if err := st.Save(ctx, nil, []store.Transaction{mk("3", "SQ *FERRY PLAZA FARMERS MKT", -3100), mk("4", "TST* CASA LUPE - SF 3", -5000)}); err != nil {
		t.Fatal(err)
	}
	if g := byID()["4"]; g.Merchant != "Casa Lupe" || g.Category != "Dining" {
		t.Errorf("cached label not applied to a new transaction on save: %+v", g)
	}
	if _, err := e.Run(ctx, true); err != nil {
		t.Fatal(err)
	}
	if g := byID()["3"]; g.Category != "Groceries" || g.CategorySource != "user" {
		t.Errorf("correction lost: %+v", g)
	}
	if len(model.examples) != 1 || model.examples[0].Category != "Groceries" {
		t.Errorf("correction not sent as an example: %+v", model.examples)
	}
}
