// Package service implements the WiseXpense gRPC API.
package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/noahnghg/WiseXpense/server/gen/wisexpense/v1"
	"github.com/noahnghg/WiseXpense/server/internal/categorize"
	"github.com/noahnghg/WiseXpense/server/internal/demo"
	"github.com/noahnghg/WiseXpense/server/internal/enrich"
	"github.com/noahnghg/WiseXpense/server/internal/insights"
	"github.com/noahnghg/WiseXpense/server/internal/simplefin"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

const (
	keyAccessURL = "simplefin_access_url"
	keyLastSync  = "last_sync"
	keyDataMode  = "data_mode" // "demo" or "live": what the stored rows came from
)

type Config struct {
	SetupToken string // SimpleFIN setup token, claimed once on first start
	AccessURL  string // or an access URL directly
}

type Service struct {
	pb.UnimplementedWiseXpenseServer

	store  *store.Store
	claude *insights.Claude // nil when no API key
	loc    *time.Location
	now    func() time.Time

	syncMu sync.Mutex

	urlMu     sync.RWMutex
	accessURL string

	enricher *enrich.Enricher
	enrichMu sync.Mutex // one enrichment run at a time

	cacheMu   sync.Mutex
	cachedAt  time.Time // last_sync the cached insights were built from
	cached    []insights.Insight
	cachedSrc string
}

func New(ctx context.Context, st *store.Store, claude *insights.Claude, cfg Config) (*Service, error) {
	s := &Service{store: st, claude: claude, loc: time.Local, now: time.Now}
	var model enrich.Classifier // stays a nil interface without a key
	if claude != nil {
		model = claude
	}
	s.enricher = enrich.New(st, model)
	if err := s.backfill(ctx); err != nil {
		return nil, fmt.Errorf("prepare older transactions: %w", err)
	}

	saved, err := st.Setting(ctx, keyAccessURL)
	if err != nil {
		return nil, err
	}
	switch {
	case cfg.AccessURL != "":
		s.accessURL = cfg.AccessURL
	case saved != "":
		s.accessURL = saved
	case cfg.SetupToken != "":
		// A bad token must not stop the server: a new one can be entered in
		// the web app.
		if err := s.Connect(ctx, cfg.SetupToken); err != nil {
			slog.Error("SimpleFIN connection failed; continuing without it", "err", err)
		}
	}
	return s, nil
}

// Connect claims a SimpleFIN setup token and saves the access URL it yields.
func (s *Service) Connect(ctx context.Context, setupToken string) error {
	url, err := simplefin.Claim(ctx, setupToken)
	if err != nil {
		return err
	}
	if err := s.store.SetSetting(ctx, keyAccessURL, url); err != nil {
		return err
	}
	s.urlMu.Lock()
	s.accessURL = url
	s.urlMu.Unlock()
	slog.Info("SimpleFIN connected; access URL saved, setup token is no longer needed")
	return nil
}

func (s *Service) url() string {
	s.urlMu.RLock()
	defer s.urlMu.RUnlock()
	return s.accessURL
}

func (s *Service) Live() bool { return s.url() != "" }

// Months summarizes the last n calendar months, oldest first, ending with
// the current one.
func (s *Service) Months(ctx context.Context, n int) ([]store.Summary, error) {
	now := s.now().In(s.loc)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, s.loc)
	out := make([]store.Summary, 0, n)
	for i := n - 1; i >= 0; i-- {
		sum, err := s.store.MonthSummary(ctx, first.AddDate(0, -i, 0), s.loc)
		if err != nil {
			return nil, err
		}
		out = append(out, sum)
	}
	return out, nil
}

// backfill gives transactions saved by older versions a merchant key.
func (s *Service) backfill(ctx context.Context) error {
	all, err := s.store.Transactions(ctx, store.TxnFilter{})
	if err != nil {
		return err
	}
	var missing []store.Transaction
	for _, t := range all {
		if t.MerchantKey == "" {
			enrich.Prepare(&t)
			missing = append(missing, t)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slog.Info("preparing older transactions for enrichment", "count", len(missing))
	return s.store.Save(ctx, nil, missing)
}

// runEnrich labels new merchants with Claude (rules only without a key).
func (s *Service) runEnrich(ctx context.Context, redo bool) (enrich.Stats, error) {
	s.enrichMu.Lock()
	defer s.enrichMu.Unlock()
	st, err := s.enricher.Run(ctx, redo)
	if st.Updated > 0 {
		s.invalidateInsights()
	}
	return st, err
}

// EnrichInBackground runs Enrich without holding up the caller, e.g. after
// a sync. It skips the run if one is already going.
func (s *Service) EnrichInBackground() {
	if s.claude == nil {
		return
	}
	go func() {
		if !s.enrichMu.TryLock() {
			return
		}
		defer s.enrichMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		st, err := s.enricher.Run(ctx, false)
		if st.Updated > 0 {
			s.invalidateInsights()
		}
		if err != nil {
			slog.Error("enrichment failed", "err", err)
			return
		}
		slog.Info("enriched", "labeled", st.Labeled, "pending", st.Pending, "transactions_updated", st.Updated)
	}()
}

func (s *Service) invalidateInsights() {
	s.cacheMu.Lock()
	s.cached = nil
	s.cacheMu.Unlock()
}

func (s *Service) LastSync(ctx context.Context) time.Time {
	v, _ := s.store.Setting(ctx, keyLastSync)
	t, _ := time.Parse(time.RFC3339, v)
	return t
}

// Stale reports whether the stored data is older than maxAge or came from
// the other mode (demo rows while live, or the reverse).
func (s *Service) Stale(ctx context.Context, maxAge time.Duration) bool {
	want := "demo"
	if s.Live() {
		want = "live"
	}
	if mode, _ := s.store.Setting(ctx, keyDataMode); mode != want {
		return true
	}
	last := s.LastSync(ctx)
	return last.IsZero() || s.now().Sub(last) >= maxAge
}

// DoSync refreshes the database: from SimpleFIN when live, from the demo
// generator otherwise.
func (s *Service) DoSync(ctx context.Context, days int) (*pb.SyncResponse, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()

	now := s.now()
	resp := &pb.SyncResponse{}
	if !s.Live() {
		// SimpleFIN only goes back 90 days, so older real history could never
		// be fetched again if sample data overwrote it.
		if mode, _ := s.store.Setting(ctx, keyDataMode); mode == "live" {
			return nil, errors.New("this database holds real bank data but no SimpleFIN connection is set; reconnect instead of loading sample data")
		}
		accounts, txns := demo.Data(now.In(s.loc))
		if err := s.store.Replace(ctx, accounts, txns); err != nil {
			return nil, err
		}
		resp.Accounts, resp.Transactions = int32(len(accounts)), int32(len(txns))
		resp.Warnings = []string{"demo mode: no SimpleFIN credentials set, loaded sample data"}
	} else {
		if days <= 0 {
			days = s.syncWindow(ctx, now)
		}
		set, err := simplefin.Fetch(ctx, s.url(), now.AddDate(0, 0, -days))
		if err != nil {
			return nil, err
		}
		accounts, txns, warnings := convert(set)
		// The first live sync clears out any demo rows.
		write := s.store.Save
		if mode, _ := s.store.Setting(ctx, keyDataMode); mode != "live" {
			write = s.store.Replace
		}
		if err := write(ctx, accounts, txns); err != nil {
			return nil, err
		}
		resp.Accounts, resp.Transactions = int32(len(accounts)), int32(len(txns))
		resp.Warnings = append(set.Errors, warnings...)
	}
	mode := "demo"
	if s.Live() {
		mode = "live"
	}
	if err := s.store.SetSetting(ctx, keyDataMode, mode); err != nil {
		return nil, err
	}
	if err := s.store.SetSetting(ctx, keyLastSync, now.UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	return resp, nil
}

// syncWindow is how many days to fetch: everything since the last live
// sync plus a week of overlap for late-posting transactions, or 89 days the
// first time (SimpleFIN caps a request at 90 and recommends 45).
func (s *Service) syncWindow(ctx context.Context, now time.Time) int {
	last := s.LastSync(ctx)
	if mode, _ := s.store.Setting(ctx, keyDataMode); mode != "live" || last.IsZero() {
		return 89
	}
	return min(int(now.Sub(last).Hours()/24)+7, 89)
}

func convert(set *simplefin.AccountSet) ([]store.Account, []store.Transaction, []string) {
	var accounts []store.Account
	var txns []store.Transaction
	var warnings []string
	for _, a := range set.Accounts {
		bal, err1 := simplefin.Cents(a.Balance)
		avail, err2 := simplefin.Cents(a.AvailableBalance)
		if err1 != nil || err2 != nil {
			warnings = append(warnings, fmt.Sprintf("account %s: unreadable balance", a.Name))
		}
		if a.AvailableBalance == "" {
			avail = bal
		}
		cur := a.Currency
		if cur == "" {
			cur = "USD"
		}
		accounts = append(accounts, store.Account{
			ID: a.ID, Name: a.Name, Institution: a.Org.Name, Currency: cur,
			Balance: bal, Available: avail, BalanceDate: time.Unix(a.BalanceDate, 0),
		})
		for _, t := range a.Transactions {
			if t.Pending {
				continue
			}
			cents, err := simplefin.Cents(t.Amount)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("skipped transaction %s: %v", t.ID, err))
				continue
			}
			desc := strings.TrimSpace(t.Description)
			if desc == "" {
				desc = t.Payee
			}
			txn := store.Transaction{
				// SimpleFIN ids are only unique within an account.
				ID: a.ID + ":" + t.ID, AccountID: a.ID, Posted: time.Unix(t.Posted, 0),
				Amount: cents, Description: desc,
			}
			enrich.Prepare(&txn)
			txns = append(txns, txn)
		}
	}
	return accounts, txns, warnings
}

// --- gRPC handlers ---

func (s *Service) GetStatus(ctx context.Context, _ *pb.GetStatusRequest) (*pb.GetStatusResponse, error) {
	accounts, txns, err := s.store.Counts(ctx)
	if err != nil {
		return nil, internal(err)
	}
	resp := &pb.GetStatusResponse{
		Mode:             pb.Mode_MODE_DEMO,
		AiEnabled:        s.claude != nil,
		AccountCount:     int32(accounts),
		TransactionCount: int32(txns),
	}
	if s.Live() {
		resp.Mode = pb.Mode_MODE_LIVE
	}
	if s.claude != nil {
		resp.AiModel = s.claude.Model()
	}
	labeled, err := s.store.LabeledCount(ctx)
	if err != nil {
		return nil, internal(err)
	}
	_, pending, err := s.store.PendingKeys(ctx, enrich.Version, false, 1)
	if err != nil {
		return nil, internal(err)
	}
	resp.AiLabeledCount, resp.PendingMerchants = int32(labeled), int32(pending)
	if t := s.LastSync(ctx); !t.IsZero() {
		resp.LastSync = timestamppb.New(t)
	}
	return resp, nil
}

func (s *Service) Sync(ctx context.Context, req *pb.SyncRequest) (*pb.SyncResponse, error) {
	resp, err := s.DoSync(ctx, int(req.GetDays()))
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "sync failed: %v", err)
	}
	s.EnrichInBackground()
	return resp, nil
}

func (s *Service) ListAccounts(ctx context.Context, _ *pb.ListAccountsRequest) (*pb.ListAccountsResponse, error) {
	accounts, err := s.store.Accounts(ctx)
	if err != nil {
		return nil, internal(err)
	}
	resp := &pb.ListAccountsResponse{}
	for _, a := range accounts {
		resp.Accounts = append(resp.Accounts, &pb.Account{
			Id: a.ID, Name: a.Name, Institution: a.Institution, Currency: a.Currency,
			BalanceCents: a.Balance, AvailableCents: a.Available, BalanceDate: timestamppb.New(a.BalanceDate),
		})
	}
	return resp, nil
}

func (s *Service) ListTransactions(ctx context.Context, req *pb.ListTransactionsRequest) (*pb.ListTransactionsResponse, error) {
	days, limit := int(req.GetDays()), int(req.GetLimit())
	if days <= 0 {
		days = 30
	}
	if limit <= 0 {
		limit = 100
	}
	txns, err := s.store.Transactions(ctx, store.TxnFilter{
		Since: s.now().AddDate(0, 0, -days), AccountID: req.GetAccountId(),
		Category: req.GetCategory(), Limit: limit,
	})
	if err != nil {
		return nil, internal(err)
	}
	resp := &pb.ListTransactionsResponse{}
	for _, t := range txns {
		resp.Transactions = append(resp.Transactions, &pb.Transaction{
			Id: t.ID, AccountId: t.AccountID, Posted: timestamppb.New(t.Posted),
			AmountCents: t.Amount, Description: t.Description, Category: t.Category,
			Merchant: t.Merchant, CategorySource: t.CategorySource,
		})
	}
	return resp, nil
}

func (s *Service) GetSpendingSummary(ctx context.Context, req *pb.GetSpendingSummaryRequest) (*pb.GetSpendingSummaryResponse, error) {
	month := s.now().In(s.loc)
	if m := req.GetMonth(); m != "" {
		t, err := time.ParseInLocation("2006-01", m, s.loc)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, `month must look like "2026-12"`)
		}
		month = t
	}
	sum, err := s.store.MonthSummary(ctx, month, s.loc)
	if err != nil {
		return nil, internal(err)
	}
	resp := &pb.GetSpendingSummaryResponse{Month: sum.Month, IncomeCents: sum.Income, SpentCents: sum.Spent}
	for _, c := range sum.Categories {
		resp.Categories = append(resp.Categories, &pb.CategorySpend{Category: c.Category, SpentCents: c.Spent, Count: int32(c.Count)})
	}
	return resp, nil
}

func (s *Service) GetInsights(ctx context.Context, _ *pb.GetInsightsRequest) (*pb.GetInsightsResponse, error) {
	last := s.LastSync(ctx)
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()

	if s.cached == nil || !s.cachedAt.Equal(last) {
		snap, err := s.snapshot(ctx)
		if err != nil {
			return nil, internal(err)
		}
		list, src := insights.Rules(snap), "rules"
		if s.claude != nil {
			// Finish even if the caller leaves: the answer is paid for, and
			// the fallback would otherwise stay cached until the next sync.
			aiCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
			defer cancel()
			if ai, err := s.claude.Insights(aiCtx, snap); err != nil {
				slog.Warn("claude insights failed, using rules", "err", err)
			} else if len(ai) > 0 {
				list, src = ai, "claude"
			}
		}
		s.cached, s.cachedSrc, s.cachedAt = list, src, last
	}

	resp := &pb.GetInsightsResponse{Source: s.cachedSrc}
	for _, in := range s.cached {
		resp.Insights = append(resp.Insights, &pb.Insight{Title: in.Title, Body: in.Body, Tone: pb.Tone(in.Tone)})
	}
	return resp, nil
}

func (s *Service) Ask(ctx context.Context, req *pb.AskRequest) (*pb.AskResponse, error) {
	q := strings.TrimSpace(req.GetQuestion())
	if q == "" {
		return nil, status.Error(codes.InvalidArgument, "question is empty")
	}
	if s.claude == nil {
		return nil, status.Error(codes.FailedPrecondition, "Ask needs ANTHROPIC_API_KEY set in .env")
	}
	snap, err := s.snapshot(ctx)
	if err != nil {
		return nil, internal(err)
	}
	now := s.now()
	older, err := s.store.Transactions(ctx, store.TxnFilter{Since: now.AddDate(0, 0, -90), Until: now.AddDate(0, 0, -30)})
	if err != nil {
		return nil, internal(err)
	}
	answer, err := s.claude.Ask(ctx, snap, older, q)
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}
	return &pb.AskResponse{Answer: answer}, nil
}

func (s *Service) snapshot(ctx context.Context) (insights.Snapshot, error) {
	now := s.now().In(s.loc)
	snap := insights.Snapshot{Now: now}
	var err error
	if snap.ThisMonth, err = s.store.MonthSummary(ctx, now, s.loc); err != nil {
		return snap, err
	}
	if snap.LastMonth, err = s.store.MonthSummary(ctx, now.AddDate(0, 0, -now.Day()), s.loc); err != nil {
		return snap, err
	}
	if snap.Recent, err = s.store.Transactions(ctx, store.TxnFilter{Since: now.AddDate(0, 0, -30)}); err != nil {
		return snap, err
	}
	if snap.Accounts, err = s.store.Accounts(ctx); err != nil {
		return snap, err
	}
	snap.Recurring, err = s.recurring(ctx)
	return snap, err
}

func (s *Service) recurring(ctx context.Context) ([]enrich.Recurring, error) {
	txns, err := s.store.Transactions(ctx, store.TxnFilter{Since: s.now().AddDate(0, 0, -120)})
	if err != nil {
		return nil, err
	}
	return enrich.FindRecurring(txns), nil
}

func (s *Service) Enrich(ctx context.Context, req *pb.EnrichRequest) (*pb.EnrichResponse, error) {
	if s.claude == nil {
		return nil, status.Error(codes.FailedPrecondition, "enrichment needs ANTHROPIC_API_KEY set in .env")
	}
	st, err := s.runEnrich(ctx, req.GetRedo())
	if err != nil {
		return nil, internal(err)
	}
	return &pb.EnrichResponse{Labeled: int32(st.Labeled), Pending: int32(st.Pending), TransactionsUpdated: int32(st.Updated)}, nil
}

func (s *Service) SetMerchantCategory(ctx context.Context, req *pb.SetMerchantCategoryRequest) (*pb.SetMerchantCategoryResponse, error) {
	cat, ok := categorize.Canonical(req.GetCategory())
	if !ok {
		return nil, status.Errorf(codes.InvalidArgument, "unknown category %q; use one of: %s",
			req.GetCategory(), strings.Join(categorize.Names(), ", "))
	}
	if strings.TrimSpace(req.GetMerchant()) == "" {
		return nil, status.Error(codes.InvalidArgument, "merchant is empty")
	}
	s.enrichMu.Lock()
	n, err := s.enricher.Correct(ctx, req.GetMerchant(), cat)
	s.enrichMu.Unlock()
	if err != nil {
		return nil, internal(err)
	}
	if n == 0 {
		return nil, status.Errorf(codes.NotFound, "no transactions from %q; use the merchant name shown by `transactions`", req.GetMerchant())
	}
	s.invalidateInsights()
	return &pb.SetMerchantCategoryResponse{TransactionsUpdated: int32(n)}, nil
}

func (s *Service) ListRecurring(ctx context.Context, _ *pb.ListRecurringRequest) (*pb.ListRecurringResponse, error) {
	charges, err := s.recurring(ctx)
	if err != nil {
		return nil, internal(err)
	}
	resp := &pb.ListRecurringResponse{}
	for _, c := range charges {
		resp.MonthlyTotalCents += c.Monthly
		resp.Charges = append(resp.Charges, &pb.RecurringCharge{
			Merchant: c.Merchant, Category: c.Category, Cadence: pb.Cadence(c.Cadence),
			AmountCents: c.Amount, MonthlyCents: c.Monthly, Occurrences: int32(c.Occurrences),
			LastCharged: timestamppb.New(c.LastCharged), NextExpected: timestamppb.New(c.NextExpected),
		})
	}
	return resp, nil
}

func internal(err error) error {
	slog.Error("internal error", "err", err)
	return status.Error(codes.Internal, "internal error")
}
