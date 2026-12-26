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
		{"TACO BELL 1234", -900, "Dining"},
		{"Current Electronics", -900, "Other"},
		{"E-TRANSFER RENT", -90000, "Transfer"},
		{"Maple St Rent", -90000, "Housing"},
	}
	for _, c := range cases {
		if got := Category(c.desc, c.amount); got != c.want {
			t.Errorf("Category(%q, %d) = %s; want %s", c.desc, c.amount, got, c.want)
		}
	}
}
