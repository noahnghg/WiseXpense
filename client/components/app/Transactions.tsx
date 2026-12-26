"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Button, CARD, ErrorNote, INPUT, PAGE } from "@/components/app/ui";
import { api, errorText, type Overview, type Transaction } from "@/lib/api";
import { dayLabel, money } from "@/lib/format";
import { PALETTE } from "@/lib/tone";

type Page = { transactions: Transaction[]; more: boolean };

export function Transactions({
  data,
  category,
  onCategory,
  onChanged,
}: {
  data: Overview;
  category: string;
  onCategory: (c: string) => void;
  onChanged: () => void;
}) {
  const [query, setQuery] = useState("");
  const [account, setAccount] = useState("");
  const [list, setList] = useState<Transaction[]>();
  const [more, setMore] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const request = useRef(0);

  const load = useCallback(
    async (offset: number) => {
      const id = ++request.current; // answers to older requests are ignored
      const q = new URLSearchParams({ q: query, account, category, offset: String(offset) });
      try {
        const page = await api<Page>(`transactions?${q}`);
        if (id !== request.current) return;
        setList((old) => (offset ? [...(old ?? []), ...page.transactions] : page.transactions));
        setMore(page.more);
        setError("");
      } catch (e) {
        if (id === request.current) setError(errorText(e));
      }
    },
    [query, account, category],
  );

  useEffect(() => {
    const t = setTimeout(() => load(0), query ? 250 : 0);
    return () => clearTimeout(t);
  }, [load, query, data.last_sync]);

  const recategorize = async (t: Transaction, to: string) => {
    try {
      const { updated } = await api<{ updated: number }>("category", "POST", {
        merchant: t.merchant,
        category: to,
      });
      setNotice(
        `${t.merchant} is now ${to}${updated > 1 ? ` (${updated} transactions)` : ""}. New ones will follow.`,
      );
      setError("");
      await load(0);
      onChanged();
    } catch (e) {
      setError(errorText(e));
    }
  };

  const accounts = new Map(data.accounts.map((a) => [a.id, a]));
  const days = new Map<string, Transaction[]>();
  for (const t of list ?? []) {
    const label = dayLabel(t.posted);
    days.set(label, [...(days.get(label) ?? []), t]);
  }

  return (
    <main className={PAGE}>
      <div className="mb-6 grid gap-3 sm:grid-cols-[1fr_200px_220px]">
        <input
          className={INPUT}
          type="search"
          placeholder="Search transactions"
          aria-label="Search transactions"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <select className={INPUT} aria-label="Category" value={category} onChange={(e) => onCategory(e.target.value)}>
          <option value="">All categories</option>
          {data.category_names.map((c) => (
            <option key={c}>{c}</option>
          ))}
        </select>
        <select className={INPUT} aria-label="Account" value={account} onChange={(e) => setAccount(e.target.value)}>
          <option value="">All accounts</option>
          {data.accounts.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}
            </option>
          ))}
        </select>
      </div>

      <div className="flex flex-col gap-6">
        <ErrorNote>{error}</ErrorNote>
        {notice && (
          <p role="status" className="rounded-xl bg-[#EFF3E6] px-4 py-3 text-[14px] text-[#4A6318]">
            {notice}
          </p>
        )}
        {list?.length === 0 && <p className="text-[15px] text-ink-muted">No transactions match.</p>}
        {[...days].map(([label, items]) => (
          <section key={label}>
            <h2 className="mb-2.5 text-[14px] font-bold text-ink-soft">{label}</h2>
            <ul className={`${CARD} !py-1`}>
              {items.map((t) => (
                <li
                  key={t.id}
                  className="flex items-center justify-between gap-3 border-b border-navy/6 py-3 last:border-0"
                >
                  <div className="min-w-0">
                    <div className="truncate text-[15px] font-semibold" title={t.description}>
                      {t.merchant}
                    </div>
                    <div className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[13px] text-ink-muted">
                      <select
                        aria-label={`Category for ${t.merchant}`}
                        className="-ml-1 cursor-pointer rounded-md border border-transparent bg-transparent py-0.5 font-semibold hover:border-navy/20"
                        value={t.category}
                        onChange={(e) => recategorize(t, e.target.value)}
                      >
                        {data.category_names.map((c) => (
                          <option key={c}>{c}</option>
                        ))}
                      </select>
                      <span className="truncate">· {accounts.get(t.account_id)?.name}</span>
                    </div>
                  </div>
                  <div
                    className="shrink-0 font-serif text-lg font-semibold"
                    style={{ color: t.amount > 0 ? PALETTE.success : PALETTE.navy }}
                  >
                    {t.amount > 0 && "+"}
                    {money(t.amount, accounts.get(t.account_id)?.currency)}
                  </div>
                </li>
              ))}
            </ul>
          </section>
        ))}
        {more && (
          <Button tone="plain" className="self-center" onClick={() => load(list?.length ?? 0)}>
            Show more
          </Button>
        )}
      </div>
    </main>
  );
}
