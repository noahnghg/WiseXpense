package insights

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/noahnghg/WiseXpense/server/internal/categorize"
	"github.com/noahnghg/WiseXpense/server/internal/enrich"
)

// The system prompt stays byte-identical across calls; only the batch varies.
var classifySystem = func() string {
	var b strings.Builder
	b.WriteString(`You turn raw bank transaction descriptions into a clean merchant name and a spending category.

Descriptions are noisy: payment-processor prefixes (SQ *, TST*, PAYPAL *), store numbers,
cities, card fragments and reference codes. Every digit has been replaced with #.

For each item return:
- merchant: the business or counterparty as a person would say it, in normal capitalization.
  "SQ *BLUE BOTTLE COFFEE ###" -> "Blue Bottle Coffee"; "AMZN Mktp US*#K#" -> "Amazon";
  "UBER *EATS PENDING" -> "Uber Eats"; "TST* CASA LUPE - SF" -> "Casa Lupe".
  For pay and transfers, name the counterparty ("Northlight Studio", "Savings transfer").
- category: exactly one from the list below.
- confidence: 0 to 1. Below 0.5 means you are guessing; the app then keeps its own rule-based category.

The sign of the amount matters: money in is usually Income or Transfer. The exception is a refund from a shop or
service, which keeps the category the purchase would have.
Payments to a credit card and moves between the user's own accounts are Transfer.

Categories:
`)
	for _, c := range categorize.Categories {
		fmt.Fprintf(&b, "- %s: %s\n", c.Name, c.Meaning)
	}
	b.WriteString("\nReturn one result per item, using the item's id. Do not skip items.")
	return b.String()
}()

var classifySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"results": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":         map[string]any{"type": "integer"},
					"merchant":   map[string]any{"type": "string"},
					"category":   map[string]any{"type": "string", "enum": categorize.Names()},
					"confidence": map[string]any{"type": "number"},
				},
				"required":             []string{"id", "merchant", "category", "confidence"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"results"},
	"additionalProperties": false,
}

// Classify labels a batch of merchants. Only masked descriptions and amounts
// are sent: no account names, balances or dates.
func (c *Claude) Classify(ctx context.Context, items []enrich.Item, examples []enrich.Example) ([]enrich.Result, error) {
	var b strings.Builder
	if len(examples) > 0 {
		b.WriteString("The user corrected these earlier. Follow their choices for similar merchants:\n")
		for _, e := range examples {
			fmt.Fprintf(&b, "- %q -> %s, %s\n", e.Description, e.Merchant, e.Category)
		}
		b.WriteString("\n")
	}
	b.WriteString("Items (id | amount | times seen | description):\n")
	for i, it := range items {
		fmt.Fprintf(&b, "%d | %s | %d | %s\n", i, Money(it.Amount), it.Count, it.Description)
	}

	text, err := c.call(ctx, request{
		system:    classifySystem,
		prompt:    b.String(),
		maxTokens: 16000,
		// Labelling is a routine task; low effort keeps it fast and cheap.
		effort: anthropic.BetaOutputConfigEffortLow,
		format: &anthropic.BetaJSONOutputFormatParam{Schema: classifySchema},
	})
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Results []struct {
			ID         int     `json:"id"`
			Merchant   string  `json:"merchant"`
			Category   string  `json:"category"`
			Confidence float64 `json:"confidence"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, fmt.Errorf("parse labels: %w", err)
	}
	out := make([]enrich.Result, 0, len(parsed.Results))
	for _, r := range parsed.Results {
		cat, ok := categorize.Canonical(r.Category)
		if !ok {
			continue
		}
		out = append(out, enrich.Result{
			Index: r.ID, Merchant: strings.TrimSpace(r.Merchant), Category: cat,
			Confidence: min(max(r.Confidence, 0), 1),
		})
	}
	return out, nil
}
