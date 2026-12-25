package insights

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/noahnghg/WiseXpense/server/internal/enrich"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

const DefaultModel = "claude-opus-5-5"

// Models that accept server-side refusal fallbacks.
var fallbackModels = map[string]bool{
	"claude-fable-5-2": true, "claude-fable-5-1": true,
	"claude-opus-5-5": true, "claude-opus-5": true, "claude-sonnet-5-5": true,
}

const systemPrompt = `You are WiseXpense, a calm, plain-spoken personal finance companion.
You read someone's own bank transactions and tell them what is going on in a sentence or two.
Be specific: name merchants, categories and amounts. Use the precomputed totals you are given
rather than re-adding numbers. Never shame the reader. Never give investment, tax or legal advice.
Amounts are in dollars; negative means money out.`

type Claude struct {
	client anthropic.Client
	model  string
}

func NewClaude(apiKey, model string, opts ...option.RequestOption) *Claude {
	if model == "" {
		model = DefaultModel
	}
	opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	return &Claude{client: anthropic.NewClient(opts...), model: model}
}

func (c *Claude) Model() string { return c.model }

var insightSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"insights": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"title": map[string]any{"type": "string", "description": "2-5 words"},
					"body":  map[string]any{"type": "string", "description": "One or two sentences with a concrete number and, where useful, one thing to do."},
					"tone":  map[string]any{"type": "string", "enum": []string{"positive", "caution", "alert"}},
				},
				"required":             []string{"title", "body", "tone"},
				"additionalProperties": false,
			},
		},
	},
	"required":             []string{"insights"},
	"additionalProperties": false,
}

// Insights asks Claude for 3-5 insights about the snapshot.
func (c *Claude) Insights(ctx context.Context, s Snapshot) ([]Insight, error) {
	prompt := "Here is my financial data:\n\n" + describe(s) +
		"\n\nWrite 3 to 5 insights about my spending, most useful first."
	text, err := c.call(ctx, request{
		system: systemPrompt, prompt: prompt, maxTokens: 4000,
		effort: anthropic.BetaOutputConfigEffortMedium,
		format: &anthropic.BetaJSONOutputFormatParam{Schema: insightSchema},
	})
	if err != nil {
		return nil, err
	}

	var parsed struct {
		Insights []struct{ Title, Body, Tone string } `json:"insights"`
	}
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, fmt.Errorf("parse insights: %w", err)
	}
	out := make([]Insight, 0, len(parsed.Insights))
	for _, in := range parsed.Insights {
		tone := Caution
		switch in.Tone {
		case "positive":
			tone = Positive
		case "alert":
			tone = Alert
		}
		out = append(out, Insight{Title: in.Title, Body: in.Body, Tone: tone})
	}
	return out, nil
}

// Ask answers a free-form question from the user's transactions.
func (c *Claude) Ask(ctx context.Context, s Snapshot, older []store.Transaction, question string) (string, error) {
	var b strings.Builder
	b.WriteString(describe(s))
	if len(older) > 0 {
		b.WriteString("\nOlder transactions (31-90 days ago):\n")
		writeTxns(&b, older, s)
	}
	prompt := "Here is my financial data:\n\n" + b.String() +
		"\n\nMy question: " + question +
		"\n\nAnswer in a short paragraph of plain text (no markdown). If the data cannot answer it, say so."
	return c.call(ctx, request{
		system: systemPrompt, prompt: prompt, maxTokens: 8000,
		effort: anthropic.BetaOutputConfigEffortMedium,
	})
}

type request struct {
	system    string
	prompt    string
	maxTokens int64
	effort    anthropic.BetaOutputConfigEffort
	format    *anthropic.BetaJSONOutputFormatParam // nil: plain text
}

func (c *Claude) call(ctx context.Context, r request) (string, error) {
	params := anthropic.BetaMessageNewParams{
		Model:        c.model,
		MaxTokens:    r.maxTokens,
		System:       []anthropic.BetaTextBlockParam{{Text: r.system}},
		Messages:     []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(r.prompt))},
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: r.effort},
	}
	if r.format != nil {
		params.OutputConfig.Format = *r.format
	}
	if fallbackModels[c.model] {
		// If a safety classifier declines, the API retries on a fallback model.
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}

	msg, err := c.client.Beta.Messages.New(ctx, params)
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			switch apiErr.StatusCode {
			case 401:
				return "", errors.New("Claude rejected the API key (401): check ANTHROPIC_API_KEY")
			case 429:
				return "", errors.New("Claude rate limit hit (429): try again shortly")
			}
		}
		return "", fmt.Errorf("claude: %w", err)
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return "", errors.New("claude declined this request")
	}
	var out strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			out.WriteString(t.Text)
		}
	}
	if out.Len() == 0 {
		return "", errors.New("claude returned no text")
	}
	return out.String(), nil
}

// describe renders the snapshot as compact text for the prompt.
func describe(s Snapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Today is %s.\n\nAccounts:\n", s.Now.Format("Monday, January 2, 2006"))
	for _, a := range s.Accounts {
		fmt.Fprintf(&b, "- %s (%s): balance %s\n", a.Name, a.Institution, Money(a.Balance))
	}
	for _, m := range []struct {
		label string
		sum   store.Summary
	}{{"This month so far", s.ThisMonth}, {"Last month", s.LastMonth}} {
		fmt.Fprintf(&b, "\n%s (%s): income %s, spent %s\n", m.label, m.sum.Month, Money(m.sum.Income), Money(m.sum.Spent))
		for _, c := range m.sum.Categories {
			fmt.Fprintf(&b, "- %s: %s across %d transactions\n", c.Category, Money(c.Spent), c.Count)
		}
	}
	if len(s.Recurring) > 0 {
		b.WriteString("\nRecurring charges detected:\n")
		for _, r := range s.Recurring {
			fmt.Fprintf(&b, "- %s (%s): %s %s, about %s a month\n",
				r.Merchant, r.Category, Money(r.Amount), cadenceName(r.Cadence), Money(r.Monthly))
		}
	}
	b.WriteString("\nTransactions from the last 30 days (date | amount | category | merchant):\n")
	writeTxns(&b, s.Recent, s)
	return b.String()
}

func writeTxns(b *strings.Builder, txns []store.Transaction, s Snapshot) {
	for _, t := range txns {
		name := t.Merchant
		if name == "" {
			name = t.Description
		}
		fmt.Fprintf(b, "%s | %s | %s | %s\n",
			t.Posted.In(s.Now.Location()).Format("Mon Jan 2"), Money(t.Amount), t.Category, name)
	}
}

func cadenceName(c enrich.Cadence) string {
	switch c {
	case enrich.Weekly:
		return "weekly"
	case enrich.Biweekly:
		return "every two weeks"
	default:
		return "monthly"
	}
}
