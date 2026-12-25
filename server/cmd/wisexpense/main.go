// Command wisexpense is a small gRPC client for the WiseXpense server.
//
//	wisexpense status
//	wisexpense sync [-days 90]
//	wisexpense accounts
//	wisexpense transactions [-days 30] [-category Dining] [-limit 50]
//	wisexpense summary [-month 2026-12]
//	wisexpense insights
//	wisexpense ask "How much did I spend on coffee this month?"
//	wisexpense enrich [-redo]
//	wisexpense categorize "Casa Lupe" Dining
//	wisexpense recurring
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pb "github.com/noahnghg/WiseXpense/server/gen/wisexpense/v1"
	"github.com/noahnghg/WiseXpense/server/internal/insights"
)

const usage = `usage: wisexpense [-addr host:port] <command> [flags]

commands:
  status         mode, last sync, AI on/off
  sync           pull fresh data from SimpleFIN (-days N)
  accounts       balances
  transactions   recent transactions (-days N, -category X, -limit N)
  summary        spend by category for a month (-month YYYY-MM)
  insights       plain-language observations
  ask "..."      ask a question about your money (needs ANTHROPIC_API_KEY)
  enrich         clean merchant names and categorize with Claude (-redo: relabel all)
  categorize "<merchant>" <Category>
                 fix a merchant's category; sticks across syncs
  recurring      subscriptions and bills found from repeat charges
`

func main() {
	addr := flag.String("addr", envOr("WISEXPENSE_ADDR", "localhost:50051"), "server address")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}

	conn, err := grpc.NewClient(*addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	c := pb.NewWiseXpenseClient(conn)

	cmd, args := flag.Arg(0), flag.Args()[1:]
	timeout := 30 * time.Second
	switch cmd {
	case "sync", "insights", "ask":
		timeout = 3 * time.Minute
	case "enrich": // up to 10 model calls
		timeout = 15 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := runCmd(ctx, c, cmd, args); err != nil {
		if st, ok := status.FromError(err); ok {
			err = fmt.Errorf("%s: %s", st.Code(), st.Message())
		}
		fail(err)
	}
}

func runCmd(ctx context.Context, c pb.WiseXpenseClient, cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	days := fs.Int("days", 0, "days of history (sync: since last sync + 7, or 89 the first time)")
	limit := fs.Int("limit", 0, "max rows")
	category := fs.String("category", "", "filter by category")
	month := fs.String("month", "", "YYYY-MM")
	raw := fs.Bool("raw", false, "show the bank's raw description")
	redo := fs.Bool("redo", false, "relabel every merchant")
	fs.Parse(args)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	defer w.Flush()

	switch cmd {
	case "status":
		r, err := c.GetStatus(ctx, &pb.GetStatusRequest{})
		if err != nil {
			return err
		}
		mode := map[pb.Mode]string{pb.Mode_MODE_DEMO: "demo (sample data)", pb.Mode_MODE_LIVE: "live (SimpleFIN)"}[r.Mode]
		last := "never"
		if r.LastSync != nil {
			last = r.LastSync.AsTime().Local().Format("Jan 2 15:04")
		}
		ai := "off (rule-based insights)"
		if r.AiEnabled {
			ai = "on · " + r.AiModel
		}
		fmt.Fprintf(w, "mode\t%s\nlast sync\t%s\naccounts\t%d\ntransactions\t%d\nAI\t%s\n", mode, last, r.AccountCount, r.TransactionCount, ai)
		fmt.Fprintf(w, "labelled by AI/you\t%d transactions\nmerchants pending\t%d\n", r.AiLabeledCount, r.PendingMerchants)

	case "sync":
		r, err := c.Sync(ctx, &pb.SyncRequest{Days: int32(*days)})
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "synced %d accounts, %d transactions\n", r.Accounts, r.Transactions)
		for _, m := range r.Warnings {
			fmt.Fprintf(w, "note: %s\n", m)
		}

	case "accounts":
		r, err := c.ListAccounts(ctx, &pb.ListAccountsRequest{})
		if err != nil {
			return err
		}
		fmt.Fprintln(w, "ACCOUNT\tINSTITUTION\tBALANCE")
		for _, a := range r.Accounts {
			fmt.Fprintf(w, "%s\t%s\t%s %s\n", a.Name, a.Institution, insights.Money(a.BalanceCents), a.Currency)
		}

	case "transactions", "txns":
		r, err := c.ListTransactions(ctx, &pb.ListTransactionsRequest{Days: int32(*days), Category: *category, Limit: int32(*limit)})
		if err != nil {
			return err
		}
		fmt.Fprintln(w, "DATE\tAMOUNT\tCATEGORY\tBY\tMERCHANT")
		for _, t := range r.Transactions {
			name := t.Merchant
			if *raw || name == "" {
				name = t.Description
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", t.Posted.AsTime().Local().Format("Mon Jan 2"),
				insights.Money(t.AmountCents), t.Category, t.CategorySource, name)
		}

	case "summary":
		r, err := c.GetSpendingSummary(ctx, &pb.GetSpendingSummaryRequest{Month: *month})
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "%s\tincome %s\tspent %s\n\n", r.Month, insights.Money(r.IncomeCents), insights.Money(r.SpentCents))
		for _, cat := range r.Categories {
			bar := strings.Repeat("█", int(cat.SpentCents*30/max(r.SpentCents, 1)))
			fmt.Fprintf(w, "%s\t%s\t%d txns\t%s\n", cat.Category, insights.Money(cat.SpentCents), cat.Count, bar)
		}

	case "insights":
		r, err := c.GetInsights(ctx, &pb.GetInsightsRequest{})
		if err != nil {
			return err
		}
		w.Flush()
		mark := map[pb.Tone]string{pb.Tone_TONE_POSITIVE: "✓", pb.Tone_TONE_CAUTION: "•", pb.Tone_TONE_ALERT: "!"}
		for _, in := range r.Insights {
			fmt.Printf("%s %s\n  %s\n\n", mark[in.Tone], strings.ToUpper(in.Title), in.Body)
		}
		fmt.Printf("(written by %s)\n", r.Source)

	case "ask":
		q := strings.Join(fs.Args(), " ")
		r, err := c.Ask(ctx, &pb.AskRequest{Question: q})
		if err != nil {
			return err
		}
		w.Flush()
		fmt.Println(r.Answer)

	case "enrich":
		r, err := c.Enrich(ctx, &pb.EnrichRequest{Redo: *redo})
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "labelled %d merchants, %d transactions updated, %d merchants still pending\n",
			r.Labeled, r.TransactionsUpdated, r.Pending)

	case "categorize":
		if fs.NArg() != 2 {
			return fmt.Errorf(`usage: wisexpense categorize "<merchant>" <Category>`)
		}
		r, err := c.SetMerchantCategory(ctx, &pb.SetMerchantCategoryRequest{Merchant: fs.Arg(0), Category: fs.Arg(1)})
		if err != nil {
			return err
		}
		fmt.Fprintf(w, "%d transactions updated; future ones will follow\n", r.TransactionsUpdated)

	case "recurring":
		r, err := c.ListRecurring(ctx, &pb.ListRecurringRequest{})
		if err != nil {
			return err
		}
		every := map[pb.Cadence]string{pb.Cadence_CADENCE_WEEKLY: "weekly", pb.Cadence_CADENCE_BIWEEKLY: "every 2 weeks", pb.Cadence_CADENCE_MONTHLY: "monthly"}
		fmt.Fprintln(w, "MERCHANT\tCATEGORY\tAMOUNT\tEVERY\tPER MONTH\tNEXT")
		for _, ch := range r.Charges {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", ch.Merchant, ch.Category, insights.Money(ch.AmountCents),
				every[ch.Cadence], insights.Money(ch.MonthlyCents), ch.NextExpected.AsTime().Local().Format("Jan 2"))
		}
		fmt.Fprintf(w, "\ntotal\t\t\t\t%s\n", insights.Money(r.MonthlyTotalCents))

	default:
		flag.Usage()
		os.Exit(2)
	}
	return nil
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
