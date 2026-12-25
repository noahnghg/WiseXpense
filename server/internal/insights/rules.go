// Package insights turns stored transactions into short, plain-language
// observations: with Claude when an API key is set, by fixed rules otherwise.
package insights

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/noahnghg/WiseXpense/server/internal/enrich"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

type Tone int

const (
	Positive Tone = iota + 1
	Caution
	Alert
)

type Insight struct {
	Title string
	Body  string
	Tone  Tone
}

// Snapshot is everything an insight is allowed to look at.
type Snapshot struct {
	Now       time.Time
	ThisMonth store.Summary
	LastMonth store.Summary
	Recent    []store.Transaction // last 30 days, newest first
	Accounts  []store.Account
	Recurring []enrich.Recurring
}

func Money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign = "−"
		cents = -cents
	}
	dollars := fmt.Sprintf("%d", cents/100)
	var b strings.Builder
	for i, r := range dollars {
		if i > 0 && (len(dollars)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return fmt.Sprintf("%s$%s.%02d", sign, b.String(), cents%100)
}

// Rules computes insights without any model call.
func Rules(s Snapshot) []Insight {
	var out []Insight

	// 1. Pace: month-to-date everyday spend vs the same share of last month.
	// Fixed bills land on set days, so they would skew a pro-rated comparison.
	day := s.Now.Day()
	daysInMonth := time.Date(s.Now.Year(), s.Now.Month()+1, 0, 0, 0, 0, 0, s.Now.Location()).Day()
	thisFlex, lastFlex := flexible(s.ThisMonth), flexible(s.LastMonth)
	if lastFlex > 0 {
		expected := lastFlex * int64(day) / int64(daysInMonth)
		diff := thisFlex - expected
		switch {
		case diff > expected/10:
			out = append(out, Insight{"Running ahead of last month",
				fmt.Sprintf("Everyday spending is at %s so far, %s more than this point last month.", Money(thisFlex), Money(diff)), Caution})
		case diff < -expected/10:
			out = append(out, Insight{"Nice pacing",
				fmt.Sprintf("Everyday spending is at %s — %s less than this point last month. Keep it up.", Money(thisFlex), Money(-diff)), Positive})
		default:
			out = append(out, Insight{"Steady month",
				fmt.Sprintf("Everyday spending is at %s, right in line with last month's pace.", Money(thisFlex)), Positive})
		}
	}

	// 2. A category that jumped vs last month (scaled to the same number of days).
	last := map[string]int64{}
	for _, c := range s.LastMonth.Categories {
		last[c.Category] = c.Spent * int64(day) / int64(daysInMonth)
	}
	for _, c := range s.ThisMonth.Categories {
		prev := last[c.Category]
		if fixed[c.Category] || prev < 2000 || c.Spent < prev*13/10 {
			continue
		}
		out = append(out, Insight{c.Category + " is running hot",
			fmt.Sprintf("%s on %s this month, up %d%% on last month's pace.", Money(c.Spent), strings.ToLower(c.Category), (c.Spent-prev)*100/prev), Alert})
		break
	}

	// 3. Weekend vs weekday spending over the last 30 days.
	var weekend, weekday int64
	for _, t := range s.Recent {
		if t.Amount >= 0 || t.Category == "Transfer" || t.Category == "Housing" {
			continue
		}
		if wd := t.Posted.In(s.Now.Location()).Weekday(); wd == time.Saturday || wd == time.Sunday {
			weekend += -t.Amount
		} else {
			weekday += -t.Amount
		}
	}
	if weekday > 0 {
		// Per-day averages: 2 weekend days vs 5 weekdays.
		ratio := float64(weekend) / 2 / (float64(weekday) / 5)
		if ratio >= 1.5 {
			out = append(out, Insight{"Weekends cost more",
				fmt.Sprintf("You spend %.1f× more per day on weekends than on weekdays.", ratio), Caution})
		}
	}

	// 4. Recurring charges, found from repeat payments.
	var subs []string
	var subsMonthly, allMonthly int64
	for _, r := range s.Recurring {
		allMonthly += r.Monthly
		if r.Category == "Subscriptions" {
			subs = append(subs, r.Merchant)
			subsMonthly += r.Monthly
		}
	}
	if len(subs) >= 2 {
		sort.Strings(subs)
		out = append(out, Insight{"Subscription check",
			fmt.Sprintf("%d subscriptions (%s) add up to %s a month — %s a year. All your recurring charges come to %s a month.",
				len(subs), strings.Join(subs, ", "), Money(subsMonthly), Money(subsMonthly*12), Money(allMonthly)), Caution})
	}

	// 5. Biggest discretionary purchase this week.
	var big *store.Transaction
	weekAgo := s.Now.AddDate(0, 0, -7)
	for i, t := range s.Recent {
		if t.Posted.Before(weekAgo) || t.Amount >= 0 {
			continue
		}
		switch t.Category {
		case "Transfer", "Housing", "Utilities", "Income":
			continue
		}
		if big == nil || t.Amount < big.Amount {
			big = &s.Recent[i]
		}
	}
	if big != nil {
		name := big.Merchant
		if name == "" {
			name = big.Description
		}
		out = append(out, Insight{"Biggest purchase this week",
			fmt.Sprintf("%s at %s on %s.", Money(-big.Amount), name, big.Posted.In(s.Now.Location()).Format("Monday")), Caution})
	}

	if len(out) == 0 {
		out = append(out, Insight{"Not much to say yet",
			"Sync a few weeks of transactions and the story will start to fill in.", Positive})
	}
	return out
}

var fixed = map[string]bool{"Housing": true, "Utilities": true, "Subscriptions": true}

// flexible is the month's spending minus fixed bills.
func flexible(sum store.Summary) int64 {
	total := sum.Spent
	for _, c := range sum.Categories {
		if fixed[c.Category] {
			total -= c.Spent
		}
	}
	return total
}
