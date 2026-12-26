"use client";

import { useEffect, useState } from "react";
import { Bar, Button, CARD, ErrorNote, INPUT, PAGE } from "@/components/app/ui";
import { api, errorText, type Insights, type Overview as Data, type Recurring } from "@/lib/api";
import { money, monthName, shortDate } from "@/lib/format";
import { INSIGHT_TONE, PALETTE, ring } from "@/lib/tone";

export function OverviewHeader({ data, currency }: { data: Data; currency: string }) {
  const month = data.months[data.months.length - 1];
  const now = new Date();
  const hour = now.getHours();
  const greeting = hour < 12 ? "Good morning." : hour < 18 ? "Good afternoon." : "Good evening.";
  const cap = data.budgets.reduce((n, b) => n + b.cap, 0);
  const used = data.budgets.reduce((n, b) => n + b.spent, 0);
  const daysLeft = new Date(now.getFullYear(), now.getMonth() + 1, 0).getDate() - now.getDate() + 1;
  const pct = cap ? Math.max(0, Math.round((used / cap) * 100)) : 0;

  return (
    <header className="bg-navy px-5 pt-8 pb-10 text-cream sm:px-11 sm:pt-10 sm:pb-13">
      <div className="mx-auto grid max-w-[1180px] items-center gap-8 lg:grid-cols-[1fr_auto] lg:gap-12">
        <div>
          <div className="mb-3 text-xs font-bold tracking-[.18em] text-sand uppercase">
            {now.toLocaleDateString("en", { weekday: "long", month: "long", day: "numeric" })}
          </div>
          <h1 className="mb-3.5 font-serif text-[clamp(32px,4.5vw,44px)] leading-[1.1] font-medium tracking-[-.02em]">
            {greeting}
          </h1>
          <p className="max-w-[560px] text-base leading-[1.6] text-on-navy-soft text-pretty">
            You&apos;ve spent <strong className="text-cream">{money(month.spent, currency)}</strong> in{" "}
            {monthName(month.month)}, and{" "}
            <strong className="text-cream">{money(month.income, currency)}</strong> came in.
            {data.categories[0] && (
              <>
                {" "}
                Your biggest category is{" "}
                <strong className="text-sand">
                  {data.categories[0].category} at {money(data.categories[0].spent, currency)}
                </strong>
                .
              </>
            )}
          </p>
        </div>

        {cap > 0 && (
          <div className="flex items-center gap-[22px] rounded-[20px] border border-cream/14 bg-cream/6 px-6 py-5">
            <div
              className="grid size-[88px] shrink-0 place-items-center rounded-full"
              style={{ background: ring(Math.min(100, pct), "rgba(253,246,227,.12)") }}
              role="img"
              aria-label={`${pct}% of this month's budgets spent`}
            >
              <div className="grid size-[66px] place-items-center rounded-full bg-navy font-serif text-[19px] font-semibold">
                {pct}%
              </div>
            </div>
            <div>
              <div className="text-[11.5px] font-bold tracking-[.16em] text-sand uppercase">
                {used > cap ? "Over budget" : "Left in budgets"}
              </div>
              <div className="font-serif text-[36px] leading-[1.15] font-medium">
                {money(Math.abs(cap - used), currency)}
              </div>
              <div className="text-[13px] text-on-navy-soft">
                {used > cap
                  ? `of ${money(cap, currency, cap % 100 === 0)} this month`
                  : `${money(Math.floor((cap - used) / daysLeft), currency)} a day for ${daysLeft} ${daysLeft === 1 ? "day" : "days"}`}
              </div>
            </div>
          </div>
        )}
      </div>
    </header>
  );
}

export function Overview({
  data,
  currency,
  onOpenCategory,
}: {
  data: Data;
  currency: string;
  onOpenCategory: (category: string) => void;
}) {
  return (
    <main className={`${PAGE} grid items-start gap-7 lg:grid-cols-[1fr_370px] lg:gap-11`}>
      <div className="flex min-w-0 flex-col gap-7">
        <InsightList refresh={data.last_sync} />
        <AskBox enabled={data.ai} />
        <section className={CARD}>
          <h2 className="mb-4 font-serif text-xl font-semibold">Where it went this month</h2>
          {data.categories.length === 0 && <p className="text-[14px] text-ink-muted">No spending yet this month.</p>}
          <ul className="flex flex-col">
            {data.categories.map((c) => (
              <li key={c.category}>
                <button
                  type="button"
                  onClick={() => onOpenCategory(c.category)}
                  className="-mx-2 block w-[calc(100%+16px)] cursor-pointer rounded-lg px-2 py-2 text-left hover:bg-navy/4"
                >
                  <span className="mb-1.5 flex justify-between gap-3 text-[14px] font-semibold">
                    <span>
                      {c.category} <span className="font-normal text-ink-muted">· {c.count}</span>
                    </span>
                    <span>{money(c.spent, currency)}</span>
                  </span>
                  <Bar
                    label={c.category}
                    pct={(c.spent / Math.max(1, data.categories[0].spent)) * 100}
                    color={PALETTE.navy}
                  />
                </button>
              </li>
            ))}
          </ul>
        </section>
      </div>
      <aside className="flex min-w-0 flex-col gap-7">
        <CashFlow months={data.months} currency={currency} />
        <RecurringCard refresh={data.last_sync} currency={currency} />
      </aside>
    </main>
  );
}

function InsightList({ refresh }: { refresh: string }) {
  const [data, setData] = useState<Insights>();
  const [error, setError] = useState("");
  useEffect(() => {
    let stale = false;
    api<Insights>("insights").then(
      (d) => !stale && setData(d),
      (e) => !stale && setError(errorText(e)),
    );
    return () => {
      stale = true;
    };
  }, [refresh]);

  return (
    <section>
      <h2 className="mb-4 font-serif text-[27px] font-medium tracking-[-.01em]">The story so far</h2>
      <ErrorNote>{error}</ErrorNote>
      {!data && !error && <p className="text-[15px] text-ink-muted">Reading your transactions…</p>}
      <div className="flex flex-col gap-3">
        {data?.insights.map((i) => {
          const tone = INSIGHT_TONE[i.tone];
          return (
            <div
              key={i.title}
              className="rounded-2xl border px-5 py-4"
              style={{ background: tone.bg, borderColor: tone.border }}
            >
              <h3 className="mb-1 text-[14px] font-bold" style={{ color: tone.tag }}>
                {i.title}
              </h3>
              <p className="font-serif text-[17px] leading-[1.45]">{i.body}</p>
            </div>
          );
        })}
      </div>
    </section>
  );
}

function AskBox({ enabled }: { enabled: boolean }) {
  const [question, setQuestion] = useState("");
  const [answer, setAnswer] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    setAnswer("");
    try {
      setAnswer((await api<{ answer: string }>("ask", "POST", { question })).answer);
    } catch (err) {
      setError(errorText(err));
    }
    setBusy(false);
  };

  return (
    <section className={CARD}>
      <h2 className="mb-3 font-serif text-xl font-semibold">Ask about your money</h2>
      {enabled ? (
        <form onSubmit={submit} className="flex flex-col gap-3 sm:flex-row">
          <input
            className={INPUT}
            aria-label="Your question"
            placeholder="How much did I spend on coffee this month?"
            required
            maxLength={500}
            value={question}
            onChange={(e) => setQuestion(e.target.value)}
          />
          <Button type="submit" disabled={busy}>
            {busy ? "Thinking…" : "Ask"}
          </Button>
        </form>
      ) : (
        <p className="text-[14px] leading-[1.55] text-ink-muted">
          Add an <code>ANTHROPIC_API_KEY</code> to the server to ask questions in plain language.
        </p>
      )}
      <div aria-live="polite" className="mt-3 empty:hidden">
        {answer && <p className="font-serif text-[17px] leading-[1.5] whitespace-pre-wrap">{answer}</p>}
        <ErrorNote>{error}</ErrorNote>
      </div>
    </section>
  );
}

function CashFlow({ months, currency }: { months: Data["months"]; currency: string }) {
  const max = Math.max(1, ...months.map((m) => Math.max(m.spent, m.income)));
  return (
    <section className={CARD}>
      <h2 className="mb-1 font-serif text-xl font-semibold">Cash flow</h2>
      <div className="mb-4 flex gap-4 text-[12.5px] text-ink-muted">
        <span className="flex items-center gap-1.5">
          <span className="size-2.5 rounded-[3px] bg-navy" /> Spent
        </span>
        <span className="flex items-center gap-1.5">
          <span className="size-2.5 rounded-[3px] bg-sand" /> Income
        </span>
      </div>
      <div className="flex gap-2">
        {months.map((m) => (
          <div key={m.month} className="min-w-0 flex-1 text-center">
            <div
              className="flex h-[120px] items-end justify-center gap-[3px]"
              role="img"
              aria-label={`${monthName(m.month)}: spent ${money(m.spent, currency)}, income ${money(m.income, currency)}`}
              title={`Spent ${money(m.spent, currency)}\nIncome ${money(m.income, currency)}`}
            >
              <div className="w-3.5 rounded-t-[4px] bg-navy" style={{ height: `${(Math.max(0, m.spent) / max) * 100}%` }} />
              <div className="w-3.5 rounded-t-[4px] bg-sand" style={{ height: `${(m.income / max) * 100}%` }} />
            </div>
            <div className="mt-1.5 text-[12px] font-semibold text-ink-muted">{monthName(m.month, "short")}</div>
          </div>
        ))}
      </div>
    </section>
  );
}

function RecurringCard({ refresh, currency }: { refresh: string; currency: string }) {
  const [data, setData] = useState<Recurring>();
  const [error, setError] = useState("");
  useEffect(() => {
    let stale = false;
    api<Recurring>("recurring").then(
      (d) => !stale && setData(d),
      (e) => !stale && setError(errorText(e)),
    );
    return () => {
      stale = true;
    };
  }, [refresh]);

  return (
    <section className={CARD}>
      <h2 className="mb-1 font-serif text-xl font-semibold">Repeating charges</h2>
      <ErrorNote>{error}</ErrorNote>
      {data && (
        <p className="mb-3 text-[13px] text-ink-muted">
          {data.charges.length
            ? `About ${money(data.monthly_total, currency)} a month`
            : "None found yet. It takes about three charges from the same place."}
        </p>
      )}
      <ul>
        {data?.charges.map((c) => (
          <li key={c.merchant} className="flex justify-between gap-3 border-b border-navy/6 py-2.5 last:border-0">
            <div className="min-w-0">
              <div className="truncate text-[14px] font-semibold">{c.merchant}</div>
              <div className="text-[12.5px] text-ink-muted">
                {c.cadence} · next around {shortDate(c.next).replace(/, \d+$/, "")}
              </div>
            </div>
            <div className="font-serif text-[17px] font-semibold">{money(c.amount, currency)}</div>
          </li>
        ))}
      </ul>
    </section>
  );
}
