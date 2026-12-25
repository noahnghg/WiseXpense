package enrich

import (
	"sort"
	"time"

	"github.com/noahnghg/WiseXpense/server/internal/store"
)

type Cadence int

const (
	Weekly Cadence = iota + 1
	Biweekly
	Monthly
)

// Recurring is a charge that repeats on a schedule.
type Recurring struct {
	Merchant     string
	Category     string
	Cadence      Cadence
	Amount       int64 // typical charge, positive cents
	Monthly      int64 // cost per month
	Occurrences  int
	LastCharged  time.Time
	NextExpected time.Time
}

type cadenceRule struct {
	c        Cadence
	min, max float64 // days between charges
	perMonth float64
}

var cadences = []cadenceRule{
	{Weekly, 6, 8, 52.0 / 12},
	{Biweekly, 12, 16, 26.0 / 12},
	{Monthly, 26, 35, 1},
}

// FindRecurring looks, per merchant, for outflows that repeat at a steady
// interval for a steady amount. It is plain arithmetic on cleaned merchant
// names: cheaper and more predictable than asking a model.
func FindRecurring(txns []store.Transaction) []Recurring {
	byMerchant := map[string][]store.Transaction{}
	for _, t := range txns {
		if t.Amount >= 0 || t.Category == "Transfer" {
			continue
		}
		name := t.Merchant
		if name == "" {
			name = t.MerchantKey
		}
		byMerchant[name] = append(byMerchant[name], t)
	}

	var out []Recurring
	for name, ts := range byMerchant {
		if len(ts) < 3 {
			continue
		}
		sort.Slice(ts, func(i, j int) bool { return ts[i].Posted.Before(ts[j].Posted) })

		gaps := make([]float64, len(ts)-1)
		for i := 1; i < len(ts); i++ {
			gaps[i-1] = ts[i].Posted.Sub(ts[i-1].Posted).Hours() / 24
		}
		gap := median(gaps)

		var match *cadenceRule
		for i := range cadences {
			if gap >= cadences[i].min && gap <= cadences[i].max {
				match = &cadences[i]
			}
		}
		if match == nil {
			continue
		}
		// Every gap must fit the cadence, allowing for weekends and short months.
		steady := true
		for _, g := range gaps {
			if g < match.min-2 || g > match.max+2 {
				steady = false
				break
			}
		}
		amounts := make([]float64, len(ts))
		for i, t := range ts {
			amounts[i] = float64(-t.Amount)
		}
		amount := median(amounts)
		for _, a := range amounts {
			// Within 15% (or $2) of the typical charge: price changes and
			// usage-based bills still count, random shopping does not.
			if d := a - amount; d > amount*0.15+200 || -d > amount*0.15+200 {
				steady = false
				break
			}
		}
		if !steady {
			continue
		}

		last := ts[len(ts)-1]
		out = append(out, Recurring{
			Merchant:     name,
			Category:     last.Category,
			Cadence:      match.c,
			Amount:       int64(amount),
			Monthly:      int64(amount * match.perMonth),
			Occurrences:  len(ts),
			LastCharged:  last.Posted,
			NextExpected: last.Posted.Add(time.Duration(gap*24) * time.Hour),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Monthly != out[j].Monthly {
			return out[i].Monthly > out[j].Monthly
		}
		return out[i].Merchant < out[j].Merchant
	})
	return out
}

func median(xs []float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}
