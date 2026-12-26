// Package categorize assigns a spending category from a transaction's
// description. SimpleFIN does not send categories, so keyword rules it is.
package categorize

import "strings"

type rule struct {
	category string
	keywords []string
}

// Order matters: the first matching rule wins.
var rules = []rule{
	{"Transfer", []string{"transfer", "zelle", "venmo", "autopay", "payment thank you", "credit card payment", "crcardpmt", "card pmt"}},
	{"Income", []string{"payroll", "paycheck", "direct dep", "salary", "deposit"}},
	{"Housing", []string{"rent ", "mortgage", "property mgmt", "hoa"}},
	{"Utilities", []string{"hydro", "pg&e", "electric", "water", "gas co", "internet", "comcast", "rogers", "bell canada", "bell mobility", "telus", "verizon", "at&t", "t-mobile"}},
	{"Subscriptions", []string{"spotify", "netflix", "hulu", "disney", "apple.com/bill", "youtube premium", "prime video", "icloud", "patreon"}},
	{"Groceries", []string{"grocery", "trader joe", "whole foods", "safeway", "kroger", "costco", "walmart", "aldi", "loblaws", "sobeys", "farmers market"}},
	{"Coffee", []string{"starbucks", "coffee", "tim hortons", "blue bottle", "cafe"}},
	{"Dining", []string{"restaurant", "doordash", "uber eats", "ubereats", "skip", "grubhub", "mcdonald", "chipotle", "pizza", "sushi", "bar ", "grill", "kitchen", "taco"}},
	{"Transport", []string{"uber", "lyft", "transit", "metro", "shell", "esso", "chevron", "petro", "parking", "presto"}},
	{"Health", []string{"pharmacy", "cvs", "walgreens", "shoppers drug", "dental", "clinic", "gym", "fitness"}},
	{"Shopping", []string{"amazon", "amzn", "target", "best buy", "ikea", "etsy", "shop"}},
	{"Entertainment", []string{"cinema", "theatre", "theater", "steam", "playstation", "xbox", "ticketmaster", "concert"}},
	{"Travel", []string{"airline", "air canada", "delta", "united", "airbnb", "hotel", "expedia"}},
}

// Category returns the best-guess category for a description and amount
// (in cents; positive is money in).
func Category(description string, amount int64) string {
	d := strings.ToLower(description) + " "
	for _, r := range rules {
		if r.category == "Income" && amount <= 0 {
			continue
		}
		for _, k := range r.keywords {
			if hasWord(d, k) {
				return r.category
			}
		}
	}
	if amount > 0 {
		return "Income"
	}
	return "Other"
}

// hasWord reports whether keyword occurs in d at the start of a word, so
// "rent" does not match "current". The end is open: "disney" matches
// "disneyplus". A trailing space in the keyword closes it.
func hasWord(d, keyword string) bool {
	for from := 0; ; {
		i := strings.Index(d[from:], keyword)
		if i < 0 {
			return false
		}
		i += from
		if i == 0 || !isAlnum(d[i-1]) {
			return true
		}
		from = i + 1
	}
}

func isAlnum(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
}

// Categories is the fixed list every label must come from, with the meaning
// Claude is given for each.
var Categories = []struct{ Name, Meaning string }{
	{"Income", "pay, interest and other money coming in, except refunds"},
	{"Transfer", "moving money between the user's own accounts, credit card payments, savings sweeps"},
	{"Housing", "rent, mortgage, property tax, HOA"},
	{"Utilities", "electricity, water, gas, internet, phone"},
	{"Subscriptions", "streaming, software, memberships billed on a schedule"},
	{"Groceries", "supermarkets and food for home"},
	{"Coffee", "coffee shops and cafés"},
	{"Dining", "restaurants, bars, takeout and food delivery"},
	{"Transport", "rideshare, transit, fuel, parking, car costs"},
	{"Health", "pharmacy, doctors, dental, gym and fitness"},
	{"Shopping", "general retail, online stores, clothing, electronics"},
	{"Entertainment", "movies, games, events, hobbies"},
	{"Travel", "flights, hotels, rentals while travelling"},
	{"Education", "tuition, courses, books for study"},
	{"Fees", "bank fees, interest charged, late fees"},
	{"Other", "anything that fits none of the above"},
}

// Canonical returns the category name matching s case-insensitively.
func Canonical(s string) (string, bool) {
	for _, c := range Categories {
		if strings.EqualFold(c.Name, strings.TrimSpace(s)) {
			return c.Name, true
		}
	}
	return "", false
}

// Names lists the category names in order.
func Names() []string {
	out := make([]string, len(Categories))
	for i, c := range Categories {
		out[i] = c.Name
	}
	return out
}
