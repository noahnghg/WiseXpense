"use client";

import { useCallback, useEffect, useState } from "react";
import { Accounts } from "@/components/app/Accounts";
import { Budgets } from "@/components/app/Budgets";
import { Goals } from "@/components/app/Goals";
import { Overview, OverviewHeader } from "@/components/app/Overview";
import { Settings } from "@/components/app/Settings";
import { SignIn } from "@/components/app/SignIn";
import { Transactions } from "@/components/app/Transactions";
import { Button } from "@/components/app/ui";
import { Logo } from "@/components/Logo";
import { api, ApiError, errorText, type Overview as Data } from "@/lib/api";
import { ago, monthName } from "@/lib/format";

const TABS = ["Overview", "Transactions", "Budgets", "Goals", "Accounts", "Settings"] as const;
type Tab = (typeof TABS)[number];

type State =
  | { view: "loading" }
  | { view: "signed-out" }
  | { view: "error"; message: string }
  | { view: "ready"; data: Data };

/** The private app: real data from the Go server, behind a sign-in. */
export default function AppPage() {
  const [state, setState] = useState<State>({ view: "loading" });
  const [tab, setTab] = useState<Tab>("Overview");
  const [category, setCategory] = useState("");

  const load = useCallback(async () => {
    try {
      const { signed_in } = await api<{ signed_in: boolean }>("session");
      setState(signed_in ? { view: "ready", data: await api<Data>("overview") } : { view: "signed-out" });
    } catch (e) {
      if (e instanceof ApiError && e.code === "signed_out") setState({ view: "signed-out" });
      // A failed refresh keeps the page, and anything half-typed on it.
      else setState((old) => (old.view === "ready" ? old : { view: "error", message: errorText(e) }));
    }
  }, []);

  useEffect(() => {
    load();
    // Coming back to the tab later shows fresh numbers, or the sign-in page.
    const onVisible = () => document.visibilityState === "visible" && load();
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [load]);

  if (state.view === "loading") return <div className="min-h-screen bg-cream" />;
  if (state.view === "signed-out") {
    return (
      <SignIn
        onSignedIn={() => {
          setTab("Overview");
          load();
        }}
      />
    );
  }
  if (state.view === "error") {
    return (
      <main className="grid min-h-screen place-items-center px-5 text-center">
        <div>
          <p role="alert" className="mb-5 font-serif text-[22px]">
            {state.message}
          </p>
          <Button onClick={load}>Try again</Button>
        </div>
      </main>
    );
  }

  const { data } = state;
  const currency = data.accounts[0]?.currency ?? "USD";
  const month = monthName(data.months[data.months.length - 1].month);
  const titles: Record<Tab, string> = {
    Overview: "",
    Transactions: "Every transaction",
    Budgets: `${month} budgets`,
    Goals: "What you're saving for",
    Accounts: "Your accounts",
    Settings: "Settings",
  };
  const open = (next: Tab) => {
    setTab(next);
    window.scrollTo(0, 0);
  };

  return (
    <div className="min-h-screen bg-cream">
      {data.demo && (
        <div className="bg-sand px-5 py-2 text-center text-[13px] font-semibold text-navy">
          Sample data.{" "}
          <button type="button" className="cursor-pointer underline" onClick={() => open("Settings")}>
            Connect your bank
          </button>{" "}
          to see your own.
        </div>
      )}
      <nav className="bg-navy px-5 pt-4 pb-3 text-cream sm:px-11">
        <div className="mx-auto flex max-w-[1180px] flex-wrap items-center justify-between gap-x-6 gap-y-3">
          <Logo size={30} tone="cream" wordmark={21} />
          <div className="-mx-5 flex max-w-[100vw] gap-2 overflow-x-auto px-5 pb-1 sm:mx-0 sm:px-0">
            {TABS.map((t) => (
              <button
                key={t}
                type="button"
                aria-current={t === tab ? "page" : undefined}
                onClick={() => {
                  setCategory("");
                  open(t);
                }}
                className={`shrink-0 cursor-pointer rounded-full border px-4 py-2 text-[13.5px] font-semibold ${
                  t === tab
                    ? "border-sand bg-sand text-navy"
                    : "border-cream/25 text-on-navy-soft hover:border-sand/60"
                }`}
              >
                {t}
              </button>
            ))}
          </div>
        </div>
      </nav>

      {tab === "Overview" ? (
        <OverviewHeader data={data} currency={currency} />
      ) : (
        <header className="bg-navy px-5 pt-6 pb-8 text-cream sm:px-11">
          <h1 className="mx-auto max-w-[1180px] font-serif text-[clamp(28px,4vw,38px)] font-medium tracking-[-.02em]">
            {titles[tab]}
          </h1>
        </header>
      )}

      {tab === "Overview" && (
        <Overview
          data={data}
          currency={currency}
          onOpenCategory={(c) => {
            setCategory(c);
            open("Transactions");
          }}
        />
      )}
      {tab === "Transactions" && (
        <Transactions data={data} category={category} onCategory={setCategory} onChanged={load} />
      )}
      {tab === "Budgets" && <Budgets data={data} currency={currency} onChanged={load} />}
      {tab === "Goals" && <Goals data={data} currency={currency} onChanged={load} />}
      {tab === "Accounts" && <Accounts data={data} />}
      {tab === "Settings" && (
        <Settings data={data} onChanged={load} onSignedOut={() => setState({ view: "signed-out" })} />
      )}
      <footer className="pb-8 text-center text-[13px] text-ink-muted">Updated {ago(data.last_sync)}</footer>
    </div>
  );
}
