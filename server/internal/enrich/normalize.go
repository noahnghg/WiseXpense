// Package enrich turns raw bank descriptions into clean merchant names and
// categories.
//
// Each description is reduced to a normalized key ("SQ *BLUE BOTTLE #1234
// 12/03" and "SQ *BLUE BOTTLE #88" both become "out:blue bottle"). Each key
// is labelled once, by Claude or by you, and the label is cached, so the model
// only ever sees merchants it hasn't seen before. Without an API key the
// keyword rules in package categorize are used.
package enrich

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/noahnghg/WiseXpense/server/internal/categorize"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

var (
	digits = regexp.MustCompile(`\d`)
	// Payment-processor prefixes: "SQ *", "TST* ", "PAYPAL *", "SP ".
	processor = regexp.MustCompile(`^(sq|tst|sp|pp|paypal|py|dd|ext|pos|ckcd|chk|dbt|ach)\s*\*\s*|^(pos|dbt|ach|chk)\s+`)
	// Words banks add that say nothing about the merchant.
	filler = map[string]bool{
		"pos": true, "purchase": true, "debit": true, "card": true, "visa": true, "mastercard": true,
		"interac": true, "contactless": true, "recurring": true, "preauthorized": true, "pre-authorized": true,
		"online": true, "txn": true, "ref": true, "auth": true, "ppd": true, "web": true, "id": true,
		"pmt": true, "withdrawal": true, "checkcard": true, "inc": true, "llc": true, "ltd": true, "co": true,
	}
	// Trailing region codes, as in "UBER TRIP SAN FRANCISCO CA".
	regions = map[string]bool{}
)

func init() {
	for _, r := range strings.Fields("al ak az ar ca co ct de fl ga hi id il in ia ks ky la me md ma mi mn ms mo mt ne nv nh nj nm ny nc nd oh ok or pa ri sc sd tn tx ut vt va wa wv wi wy dc ab bc mb nb nl ns nt nu on pe qc sk yt us usa can") {
		regions[r] = true
	}
}

// Mask hides every digit, so card numbers, store numbers and references
// never leave the machine. This is what Claude sees.
func Mask(desc string) string {
	return digits.ReplaceAllString(strings.TrimSpace(desc), "#")
}

// Key is the cache key for a description: the direction of the money plus
// the description with noise removed.
func Key(desc string, amount int64) string {
	dir := "out"
	if amount > 0 {
		dir = "in"
	}
	k := Mask(strings.Join(tokens(desc), " "))
	if len(k) > 60 {
		k = k[:60]
	}
	if k == "" {
		k = "unknown"
	}
	return dir + ":" + k
}

// tokens splits a description into lower-case words, dropping processor
// prefixes, filler words, number-like tokens and trailing region codes.
func tokens(desc string) []string {
	s := processor.ReplaceAllString(strings.ToLower(strings.TrimSpace(desc)), "")
	var words []string
	for _, w := range strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("*/\\,.:;|()[]{}\"", r)
	}) {
		// Drop tokens with two or more digits, or mostly digits: dates, store
		// and card numbers, reference codes. "7-eleven" keeps its one digit.
		n := len(digits.FindAllString(w, -1))
		w = strings.Trim(w, "-_#")
		if w == "" || filler[w] || n >= 2 || n > 0 && n*2 >= len(w) {
			continue
		}
		words = append(words, w)
	}
	for len(words) > 2 && regions[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	return words
}

// CleanName is the best name possible without a model: the description's
// meaningful words in title case.
func CleanName(desc string) string {
	words := tokens(desc)
	if len(words) == 0 {
		return strings.TrimSpace(desc)
	}
	for i, w := range words {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// Prepare fills a transaction's rule-based labels and cache key before it
// is saved. Cached labels are applied by the store on save.
func Prepare(t *store.Transaction) {
	t.Category = categorize.Category(t.Description, t.Amount)
	t.MerchantKey = Key(t.Description, t.Amount)
	t.Merchant = CleanName(t.Description)
	t.CategorySource = "rules"
}
