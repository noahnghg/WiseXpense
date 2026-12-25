package enrich

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/noahnghg/WiseXpense/server/internal/store"
)

// Version marks how labels were produced. Bump it when the prompt or the
// category list changes and every model label is redone on the next run.
const Version = 1

const (
	batchSize = 40  // merchants per model call
	maxPerRun = 400 // bounds the cost of one run; the rest wait for the next
	examples  = 20  // your corrections shown to the model
)

// Item is one merchant for the model to label.
type Item struct {
	Description string // masked: digits replaced with #
	Amount      int64  // cents, from one recent transaction
	Count       int    // how many transactions share it
}

// Result is the model's label for Items[Index].
type Result struct {
	Index      int
	Merchant   string
	Category   string
	Confidence float64
}

// Example is a correction you made, shown to the model.
type Example struct {
	Description, Merchant, Category string
}

type Classifier interface {
	Classify(ctx context.Context, items []Item, examples []Example) ([]Result, error)
}

type Stats struct {
	Labeled int // merchants labelled by the model this run
	Pending int // merchants still unlabelled
	Updated int // transactions that changed
}

type Enricher struct {
	store *store.Store
	model Classifier // nil: rules only
}

func New(st *store.Store, model Classifier) *Enricher {
	return &Enricher{store: st, model: model}
}

// Run labels every merchant without a current label, then applies all
// labels. A failed batch is logged and retried next run.
func (e *Enricher) Run(ctx context.Context, redo bool) (Stats, error) {
	var st Stats
	if e.model != nil {
		pending, total, err := e.store.PendingKeys(ctx, Version, redo, maxPerRun)
		if err != nil {
			return st, err
		}
		st.Pending = total

		corrections, err := e.store.UserLabels(ctx, examples)
		if err != nil {
			return st, err
		}
		ex := make([]Example, len(corrections))
		for i, c := range corrections {
			ex[i] = Example{Description: c.Sample, Merchant: c.Merchant, Category: c.Category}
		}

		for start := 0; start < len(pending); start += batchSize {
			batch := pending[start:min(start+batchSize, len(pending))]
			labels, err := e.label(ctx, batch, ex)
			if err != nil {
				slog.Warn("enrich batch failed; will retry next run", "merchants", len(batch), "err", err)
				continue
			}
			if err := e.store.SaveLabels(ctx, labels); err != nil {
				return st, err
			}
			st.Labeled += len(labels)
			st.Pending -= len(labels)
		}
	} else if _, total, err := e.store.PendingKeys(ctx, Version, false, 1); err == nil {
		st.Pending = total
	}

	n, err := e.store.ApplyMerchants(ctx)
	st.Updated = int(n)
	return st, err
}

func (e *Enricher) label(ctx context.Context, batch []store.PendingKey, ex []Example) ([]store.Label, error) {
	items := make([]Item, len(batch))
	for i, p := range batch {
		items[i] = Item{Description: Mask(p.Description), Amount: p.Amount, Count: p.Count}
	}
	results, err := e.model.Classify(ctx, items, ex)
	if err != nil {
		return nil, err
	}
	var labels []store.Label
	seen := map[int]bool{}
	for _, r := range results {
		if r.Index < 0 || r.Index >= len(batch) || seen[r.Index] || r.Merchant == "" {
			continue
		}
		seen[r.Index] = true
		labels = append(labels, store.Label{
			Key: batch[r.Index].Key, Merchant: r.Merchant, Category: r.Category,
			Confidence: r.Confidence, Source: "claude", Version: Version,
			Sample: items[r.Index].Description,
		})
	}
	if len(labels) == 0 {
		return nil, fmt.Errorf("model returned no usable labels")
	}
	return labels, nil
}

// Correct records your category for a merchant: every key behind the name
// gets a user label, which no model run overwrites.
func (e *Enricher) Correct(ctx context.Context, merchant, category string) (int, error) {
	keys, err := e.store.KeysForMerchant(ctx, merchant, Key(merchant, -1), Key(merchant, 1))
	if err != nil {
		return 0, err
	}
	if len(keys) == 0 {
		return 0, nil
	}
	labels := make([]store.Label, len(keys))
	for i, k := range keys {
		labels[i] = store.Label{
			Key: k.Key, Merchant: k.Merchant, Category: category, Confidence: 1,
			Source: "user", Version: Version, Sample: Mask(k.Description),
		}
	}
	if err := e.store.SaveLabels(ctx, labels); err != nil {
		return 0, err
	}
	n, err := e.store.ApplyMerchants(ctx)
	return int(n), err
}
