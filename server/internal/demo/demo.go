// Package demo generates sample data so the server is useful before any bank
// is connected. Dates are relative to now, so the data never goes stale, and
// the generator is seeded, so every run produces the same story.
package demo

import (
	"fmt"
	"math/rand"
	"strings"
	"time"

	"github.com/noahnghg/WiseXpense/server/internal/enrich"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

const (
	checking = "demo-checking"
	savings  = "demo-savings"
	credit   = "demo-credit"
)

type merchant struct {
	name     string
	min, max int64 // cents
	perWeek  float64
	account  string
}

// Descriptions look like real bank text: processor prefixes, store numbers
// (%d is filled with a random number) and cities. Some defeat the keyword
// rules on purpose, which is what the Claude enrichment is for.
var everyday = []merchant{
	{"SQ *BLUE BOTTLE COFFEE #%d SAN FRANCISCO CA", 450, 780, 4, credit},
	{"TRADER JOE'S #%d QPS", 3800, 7200, 1.4, checking},
	{"SQ *FERRY PLAZA FARMERS MKT", 2200, 4100, 0.5, checking},
	{"TST* CASA LUPE - SF %d", 5400, 9800, 0.9, credit},
	{"DOORDASH*CHIPOTLE %d", 2400, 4300, 0.8, credit},
	{"UBER *TRIP HELP.UBER.COM CA", 1100, 2600, 1.2, credit},
	{"CLIPPER TRANSIT FARE %d", 275, 275, 3, checking},
	{"AMZN Mktp US*%d", 1500, 6400, 0.5, credit},
	{"CINEMARK THEATRES %d", 1800, 2600, 0.25, credit},
	{"WALGREENS #%d", 900, 3200, 0.3, checking},
}

// Data returns demo accounts and ~90 days of transactions ending at now.
func Data(now time.Time) ([]store.Account, []store.Transaction) {
	rng := rand.New(rand.NewSource(42))
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start := today.AddDate(0, 0, -90)

	var txns []store.Transaction
	add := func(account string, at time.Time, cents int64, desc string) {
		t := store.Transaction{
			ID:          fmt.Sprintf("demo-%d", len(txns)),
			AccountID:   account,
			Posted:      at,
			Amount:      cents,
			Description: desc,
		}
		enrich.Prepare(&t)
		txns = append(txns, t)
	}

	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		at := func(hour, min int) time.Time {
			return d.Add(time.Duration(hour)*time.Hour + time.Duration(min)*time.Minute)
		}
		// Payday every other Friday, with the auto-save sweep right behind it.
		if d.Weekday() == time.Friday && (d.YearDay()/7)%2 == 0 {
			add(checking, at(6, 0), 284000, fmt.Sprintf("NORTHLIGHT STUDIO PAYROLL PPD ID: %d", 1000+d.YearDay()))
			add(checking, at(6, 5), -18000, "ONLINE TRANSFER TO SAV ...7702")
			add(savings, at(6, 5), 18000, "ONLINE TRANSFER FROM CHK ...4821")
		}
		switch d.Day() {
		case 1:
			add(checking, at(8, 0), -145000, "MAPLE&5TH PROPERTY MGMT RENT")
			add(credit, at(9, 0), -1199, "SPOTIFY P"+d.Format("0102")+" STOCKHOLM")
		case 3:
			add(credit, at(9, 0), -1649, "NETFLIX.COM LOS GATOS CA")
		case 4:
			add(credit, at(9, 0), -299, "APPLE.COM/BILL 866-712-7753")
		case 5:
			add(credit, at(9, 0), -1399, "DISNEYPLUS BURBANK CA")
		case 12:
			add(checking, at(10, 0), -8900+int64(rng.Intn(1200)), "PG&E WEB ONLINE PMT")
		case 15:
			add(checking, at(10, 0), -6500, "COMCAST CABLE COMM 800-266-2278")
		case 20:
			add(checking, at(12, 0), -48000, "MERIDIAN VISA CRCARDPMT")
			add(credit, at(12, 0), 48000, "PAYMENT THANK YOU")
		}

		weekend := d.Weekday() == time.Saturday || d.Weekday() == time.Sunday
		for _, m := range everyday {
			p := m.perWeek / 7
			if weekend {
				p *= 1.8 // weekends run hotter
			}
			if rng.Float64() < p {
				cents := m.min
				if m.max > m.min {
					cents += rng.Int63n(m.max - m.min)
				}
				desc := m.name
				if strings.Contains(desc, "%d") {
					desc = fmt.Sprintf(desc, 100+rng.Intn(900))
				}
				add(m.account, at(8+rng.Intn(14), rng.Intn(60)), -cents, desc)
			}
		}
	}

	balances := map[string]int64{checking: 231844, savings: 439000, credit: -48612}
	accounts := []store.Account{
		{ID: checking, Name: "Everyday Checking", Institution: "Meridian Bank (demo)", Currency: "USD"},
		{ID: savings, Name: "High-Yield Savings", Institution: "Meridian Bank (demo)", Currency: "USD"},
		{ID: credit, Name: "Rewards Credit", Institution: "Meridian Visa (demo)", Currency: "USD"},
	}
	for i := range accounts {
		accounts[i].Balance = balances[accounts[i].ID]
		accounts[i].Available = balances[accounts[i].ID]
		accounts[i].BalanceDate = now
	}
	return accounts, txns
}
