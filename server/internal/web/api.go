package web

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	pb "github.com/noahnghg/WiseXpense/server/gen/wisexpense/v1"
	"github.com/noahnghg/WiseXpense/server/internal/categorize"
	"github.com/noahnghg/WiseXpense/server/internal/store"
)

const (
	pageSize  = 100
	maxAmount = 100_000_000_00 // cents; keeps sums far from overflowing
)

type accountJSON struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Institution string `json:"institution"`
	Currency    string `json:"currency"`
	Balance     int64  `json:"balance"`
	Available   int64  `json:"available"`
	AsOf        string `json:"as_of"`
}

type monthJSON struct {
	Month  string `json:"month"`
	Income int64  `json:"income"`
	Spent  int64  `json:"spent"`
}

type categoryJSON struct {
	Category string `json:"category"`
	Spent    int64  `json:"spent"`
	Count    int    `json:"count"`
}

type budgetJSON struct {
	Category string `json:"category"`
	Cap      int64  `json:"cap"`
	Spent    int64  `json:"spent"`
}

type goalJSON struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Target     int64  `json:"target"`
	Saved      int64  `json:"saved"`
	AccountID  string `json:"account_id"`
	TargetDate string `json:"target_date"`
}

// overview is everything the dashboard needs except the slow, model-written
// parts.
func (s *Server) overview(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	st, err := s.svc.GetStatus(ctx, &pb.GetStatusRequest{})
	if err != nil {
		return err
	}
	accounts, err := s.store.Accounts(ctx)
	if err != nil {
		return err
	}
	months, err := s.svc.Months(ctx, 6)
	if err != nil {
		return err
	}
	budgets, err := s.store.Budgets(ctx)
	if err != nil {
		return err
	}
	goals, err := s.store.Goals(ctx)
	if err != nil {
		return err
	}
	twoFactor, err := s.store.Setting(ctx, keyTOTP)
	if err != nil {
		return err
	}

	out := struct {
		Demo          bool           `json:"demo"`
		LastSync      string         `json:"last_sync"`
		AI            bool           `json:"ai"`
		TwoFactor     bool           `json:"two_factor"`
		Accounts      []accountJSON  `json:"accounts"`
		Months        []monthJSON    `json:"months"` // oldest first; the last is current
		Categories    []categoryJSON `json:"categories"`
		Budgets       []budgetJSON   `json:"budgets"`
		Goals         []goalJSON     `json:"goals"`
		CategoryNames []string       `json:"category_names"`
	}{
		Demo: st.Mode == pb.Mode_MODE_DEMO, AI: st.AiEnabled, TwoFactor: twoFactor != "",
		Accounts: []accountJSON{}, Months: []monthJSON{}, Categories: []categoryJSON{},
		Budgets: []budgetJSON{}, Goals: []goalJSON{}, CategoryNames: categorize.Names(),
	}
	if st.LastSync != nil {
		out.LastSync = st.LastSync.AsTime().Format(time.RFC3339)
	}
	balance := map[string]int64{}
	for _, a := range accounts {
		balance[a.ID] = a.Balance
		out.Accounts = append(out.Accounts, accountJSON{a.ID, a.Name, a.Institution, a.Currency,
			a.Balance, a.Available, a.BalanceDate.UTC().Format(time.RFC3339)})
	}
	for _, m := range months {
		out.Months = append(out.Months, monthJSON{m.Month, m.Income, m.Spent})
	}
	spent := map[string]int64{}
	for _, c := range months[len(months)-1].Categories {
		spent[c.Category] = c.Spent
		out.Categories = append(out.Categories, categoryJSON{c.Category, c.Spent, c.Count})
	}
	for _, b := range budgets {
		out.Budgets = append(out.Budgets, budgetJSON{b.Category, b.Cap, spent[b.Category]})
	}
	for _, g := range goals {
		// A linked account that has disappeared leaves the last typed amount.
		if bal, ok := balance[g.AccountID]; ok {
			g.Saved = bal
		}
		out.Goals = append(out.Goals, goalJSON{g.ID, g.Name, g.Target, g.Saved, g.AccountID, g.TargetDate})
	}
	return reply(w, out)
}

func (s *Server) transactions(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	offset, _ := strconv.Atoi(q.Get("offset"))
	f := store.TxnFilter{
		AccountID: q.Get("account"), Category: q.Get("category"), Query: strings.TrimSpace(q.Get("q")),
		Limit: pageSize + 1, Offset: max(offset, 0), // one extra tells us whether there is more
	}
	txns, err := s.store.Transactions(r.Context(), f)
	if err != nil {
		return err
	}
	type txnJSON struct {
		ID          string `json:"id"`
		AccountID   string `json:"account_id"`
		Posted      string `json:"posted"`
		Amount      int64  `json:"amount"`
		Merchant    string `json:"merchant"`
		Description string `json:"description"`
		Category    string `json:"category"`
		Source      string `json:"source"`
	}
	out := struct {
		Transactions []txnJSON `json:"transactions"`
		More         bool      `json:"more"`
	}{Transactions: []txnJSON{}, More: len(txns) > pageSize}
	for _, t := range txns[:min(len(txns), pageSize)] {
		out.Transactions = append(out.Transactions, txnJSON{t.ID, t.AccountID, t.Posted.UTC().Format(time.RFC3339),
			t.Amount, t.Merchant, t.Description, t.Category, t.CategorySource})
	}
	return reply(w, out)
}

func (s *Server) insights(w http.ResponseWriter, r *http.Request) error {
	resp, err := s.svc.GetInsights(r.Context(), &pb.GetInsightsRequest{})
	if err != nil {
		return err
	}
	type insightJSON struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Tone  string `json:"tone"`
	}
	out := struct {
		Source   string        `json:"source"`
		Insights []insightJSON `json:"insights"`
	}{Source: resp.Source, Insights: []insightJSON{}}
	tones := map[pb.Tone]string{pb.Tone_TONE_POSITIVE: "positive", pb.Tone_TONE_ALERT: "alert"}
	for _, in := range resp.Insights {
		tone := tones[in.Tone]
		if tone == "" {
			tone = "caution"
		}
		out.Insights = append(out.Insights, insightJSON{in.Title, in.Body, tone})
	}
	return reply(w, out)
}

func (s *Server) recurring(w http.ResponseWriter, r *http.Request) error {
	resp, err := s.svc.ListRecurring(r.Context(), &pb.ListRecurringRequest{})
	if err != nil {
		return err
	}
	type chargeJSON struct {
		Merchant string `json:"merchant"`
		Category string `json:"category"`
		Cadence  string `json:"cadence"`
		Amount   int64  `json:"amount"`
		Next     string `json:"next"`
	}
	out := struct {
		MonthlyTotal int64        `json:"monthly_total"`
		Charges      []chargeJSON `json:"charges"`
	}{MonthlyTotal: resp.MonthlyTotalCents, Charges: []chargeJSON{}}
	names := map[pb.Cadence]string{pb.Cadence_CADENCE_WEEKLY: "weekly", pb.Cadence_CADENCE_BIWEEKLY: "every 2 weeks", pb.Cadence_CADENCE_MONTHLY: "monthly"}
	for _, c := range resp.Charges {
		out.Charges = append(out.Charges, chargeJSON{c.Merchant, c.Category, names[c.Cadence], c.AmountCents,
			c.NextExpected.AsTime().Format(time.RFC3339)})
	}
	return reply(w, out)
}

func (s *Server) ask(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Question string `json:"question"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if len(in.Question) > 2000 {
		return badRequest("That question is too long.")
	}
	resp, err := s.svc.Ask(r.Context(), &pb.AskRequest{Question: in.Question})
	if err != nil {
		return err
	}
	return reply(w, map[string]string{"answer": resp.Answer})
}

func (s *Server) sync(w http.ResponseWriter, r *http.Request) error {
	resp, err := s.svc.Sync(r.Context(), &pb.SyncRequest{})
	if err != nil {
		return err
	}
	return reply(w, map[string]any{"accounts": resp.Accounts, "transactions": resp.Transactions,
		"warnings": append([]string{}, resp.Warnings...)})
}

// connect links a bank from the browser, then loads its history.
func (s *Server) connect(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		SetupToken string `json:"setup_token"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.svc.Connect(r.Context(), in.SetupToken); err != nil {
		return badRequest("Couldn't connect: " + err.Error())
	}
	return s.sync(w, r)
}

func (s *Server) setCategory(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Merchant string `json:"merchant"`
		Category string `json:"category"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	resp, err := s.svc.SetMerchantCategory(r.Context(), &pb.SetMerchantCategoryRequest{Merchant: in.Merchant, Category: in.Category})
	if err != nil {
		return err
	}
	return reply(w, map[string]int32{"updated": resp.TransactionsUpdated})
}

func (s *Server) setBudget(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Category string `json:"category"`
		Cap      int64  `json:"cap"` // 0 removes it
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	cat, ok := categorize.Canonical(in.Category)
	if !ok || cat == "Income" || cat == "Transfer" {
		return badRequest("Pick a spending category.")
	}
	if in.Cap < 0 || in.Cap > maxAmount {
		return badRequest("That budget amount isn't valid.")
	}
	if err := s.store.SetBudget(r.Context(), store.Budget{Category: cat, Cap: in.Cap}); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

func (s *Server) saveGoal(w http.ResponseWriter, r *http.Request) error {
	id := int64(0)
	if v := r.PathValue("id"); v != "" {
		var err error
		if id, err = strconv.ParseInt(v, 10, 64); err != nil || id <= 0 {
			return badRequest("Unknown goal.")
		}
	}
	var in struct {
		Name       string `json:"name"`
		Target     int64  `json:"target"`
		Saved      int64  `json:"saved"`
		AccountID  string `json:"account_id"`
		TargetDate string `json:"target_date"`
	}
	if err := decode(r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 80 {
		return badRequest("Give the goal a name of up to 80 characters.")
	}
	if in.Target <= 0 || in.Target > maxAmount {
		return badRequest("The target must be more than zero.")
	}
	if in.Saved < 0 || in.Saved > maxAmount {
		return badRequest("The saved amount isn't valid.")
	}
	if in.TargetDate != "" {
		if _, err := time.Parse(time.DateOnly, in.TargetDate); err != nil {
			return badRequest("The target date isn't valid.")
		}
	}
	ok, err := s.store.SaveGoal(r.Context(), store.Goal{ID: id, Name: in.Name, Target: in.Target,
		Saved: in.Saved, AccountID: in.AccountID, TargetDate: in.TargetDate})
	if err != nil {
		return err
	}
	if !ok {
		return &apiError{http.StatusNotFound, "not_found", "That goal no longer exists."}
	}
	return reply(w, map[string]bool{"ok": true})
}

func (s *Server) deleteGoal(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return badRequest("Unknown goal.")
	}
	if err := s.store.DeleteGoal(r.Context(), id); err != nil {
		return err
	}
	return reply(w, map[string]bool{"ok": true})
}

// export downloads every transaction, so you always hold your own copy.
func (s *Server) export(w http.ResponseWriter, r *http.Request) error {
	txns, err := s.store.Transactions(r.Context(), store.TxnFilter{})
	if err != nil {
		return err
	}
	accounts, err := s.store.Accounts(r.Context())
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, a := range accounts {
		names[a.ID] = a.Name
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="wisexpense.csv"`)
	c := csv.NewWriter(w)
	c.Write([]string{"date", "account", "merchant", "category", "amount", "description"})
	for _, t := range txns {
		c.Write([]string{t.Posted.Local().Format(time.DateOnly), csvText(names[t.AccountID]), csvText(t.Merchant),
			t.Category, decimal(t.Amount), csvText(t.Description)})
	}
	c.Flush()
	return nil // too late for an error response once rows are out
}

// csvText stops spreadsheets from running bank text as a formula.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func decimal(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s%d.%02d", sign, cents/100, cents%100)
}
