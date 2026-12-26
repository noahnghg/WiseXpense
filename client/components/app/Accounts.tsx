import { PAGE, Stat } from "@/components/app/ui";
import type { Overview } from "@/lib/api";
import { money, shortDate } from "@/lib/format";

export function Accounts({ data }: { data: Overview }) {
  // Balances in different currencies can't be added, so total each one.
  const totals = new Map<string, number>();
  for (const a of data.accounts) totals.set(a.currency, (totals.get(a.currency) ?? 0) + a.balance);

  return (
    <main className={PAGE}>
      <div className="mb-8 flex flex-wrap gap-x-12 gap-y-4">
        {[...totals].map(([currency, total]) => (
          <Stat
            key={currency}
            label={totals.size > 1 ? `Net worth · ${currency}` : "Net worth"}
            value={money(total, currency)}
          />
        ))}
      </div>
      {data.accounts.length === 0 && (
        <p className="text-[15px] text-ink-muted">No accounts yet. Connect your bank in Settings.</p>
      )}
      <div className="grid gap-6 md:grid-cols-2 lg:grid-cols-3">
        {data.accounts.map((a) => {
          const owed = a.balance < 0;
          return (
            <section
              key={a.id}
              className={`flex min-h-[170px] flex-col justify-between gap-4 rounded-[22px] border border-navy/10 px-6 py-6 ${
                owed ? "bg-panel text-navy" : "bg-navy text-cream"
              }`}
            >
              <h2 className="text-[14.5px] font-bold">{a.name}</h2>
              <div className="font-serif text-4xl leading-none font-medium">{money(a.balance, a.currency)}</div>
              <div className={`text-[13px] ${owed ? "text-ink-muted" : "text-on-navy-soft"}`}>
                <div>{a.institution}</div>
                {a.available !== a.balance && <div>{money(a.available, a.currency)} available</div>}
                <div>As of {shortDate(a.as_of)}</div>
              </div>
            </section>
          );
        })}
      </div>
    </main>
  );
}
