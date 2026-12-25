package categorize

import "testing"

func TestCategory(t *testing.T) {
	cases := []struct {
		desc   string
		amount int64
		want   string
	}{
		{"UBER EATS 1234", -2500, "Dining"},
		{"Uber trip", -1800, "Transport"},
		{"Payroll — Northlight", 284000, "Income"},
		{"Security deposit", -50000, "Other"},
		{"Shoppers Drug Mart", -1200, "Health"},
		{"Refund", 1500, "Income"},
		{"Credit card payment", -48000, "Transfer"},
	}
	for _, c := range cases {
		if got := Category(c.desc, c.amount); got != c.want {
			t.Errorf("Category(%q, %d) = %s; want %s", c.desc, c.amount, got, c.want)
		}
	}
}
