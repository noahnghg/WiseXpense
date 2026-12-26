"use client";

import { useState } from "react";
import { Button, CARD, ErrorNote, Field, INPUT, PAGE } from "@/components/app/ui";
import { api, errorText, type Goal, type Overview } from "@/lib/api";
import { money, parseMoney, shortDate } from "@/lib/format";
import { ring } from "@/lib/tone";

type Props = { data: Overview; currency: string; onChanged: () => Promise<void> };

export function Goals({ data, currency, onChanged }: Props) {
  const [editing, setEditing] = useState<number | "new" | null>(null);
  const done = async () => {
    await onChanged();
    setEditing(null);
  };

  return (
    <main className={PAGE}>
      <div className="grid gap-6 md:grid-cols-2 lg:grid-cols-3">
        {data.goals.map((g) =>
          editing === g.id ? (
            <GoalForm key={g.id} goal={g} data={data} onDone={done} onCancel={() => setEditing(null)} />
          ) : (
            <GoalCard key={g.id} goal={g} data={data} currency={currency} onEdit={() => setEditing(g.id)} />
          ),
        )}
        {editing === "new" ? (
          <GoalForm data={data} onDone={done} onCancel={() => setEditing(null)} />
        ) : (
          <button
            type="button"
            onClick={() => setEditing("new")}
            className="grid min-h-[200px] cursor-pointer place-items-center rounded-[22px] border-2 border-dashed border-navy/20 text-[15px] font-semibold text-ink-muted hover:border-gold hover:text-navy"
          >
            + New goal
          </button>
        )}
      </div>
    </main>
  );
}

/** What to set aside each month to arrive on time. */
function pace(g: Goal, currency: string) {
  if (g.saved >= g.target) return "Reached. Well done.";
  if (!g.target_date) return `${money(g.target - g.saved, currency)} to go`;
  const months = (new Date(`${g.target_date}T00:00`).getTime() - Date.now()) / (30.44 * 86400000);
  if (months <= 0) return `Was due ${shortDate(g.target_date)}`;
  const monthly = Math.ceil((g.target - g.saved) / Math.max(1, months));
  return `${money(monthly, currency)} a month gets you there by ${shortDate(g.target_date)}`;
}

function GoalCard({
  goal: g,
  data,
  currency,
  onEdit,
}: {
  goal: Goal;
  data: Overview;
  currency: string;
  onEdit: () => void;
}) {
  const pct = Math.max(0, Math.min(100, Math.floor((g.saved / g.target) * 100)));
  const account = data.accounts.find((a) => a.id === g.account_id);
  return (
    <section className={`${CARD} flex flex-col items-center gap-3 text-center`}>
      <div className="grid size-28 place-items-center rounded-full" style={{ background: ring(pct) }}>
        <div className="grid size-21 place-items-center rounded-full bg-panel font-serif text-[23px] font-semibold">
          {pct}%
        </div>
      </div>
      <h2 className="max-w-full font-serif text-[22px] font-semibold break-words">{g.name}</h2>
      <div className="text-[14px] text-ink-muted">
        {money(g.saved, currency)} of {money(g.target, currency)}
      </div>
      <div className="text-[13.5px] text-ink-soft">{pace(g, currency)}</div>
      {account && <div className="text-[13px] text-ink-muted">Follows {account.name}</div>}
      <button
        type="button"
        onClick={onEdit}
        className="cursor-pointer text-[13.5px] font-semibold text-ink-muted underline hover:text-navy"
      >
        Edit
      </button>
    </section>
  );
}

function GoalForm({
  goal,
  data,
  onDone,
  onCancel,
}: {
  goal?: Goal;
  data: Overview;
  onDone: () => Promise<void>;
  onCancel: () => void;
}) {
  const [name, setName] = useState(goal?.name ?? "");
  const [target, setTarget] = useState(goal ? String(goal.target / 100) : "");
  const [saved, setSaved] = useState(goal ? String(Math.max(0, goal.saved) / 100) : "0");
  const [account, setAccount] = useState(goal?.account_id ?? "");
  const [date, setDate] = useState(goal?.target_date ?? "");
  const [error, setError] = useState("");
  const targetCents = parseMoney(target);
  const savedCents = parseMoney(saved || "0");

  const run = async (call: () => Promise<unknown>) => {
    try {
      await call();
      await onDone();
    } catch (e) {
      setError(errorText(e));
    }
  };

  return (
    <form
      className={`${CARD} flex flex-col gap-3.5`}
      onSubmit={(e) => {
        e.preventDefault();
        run(() =>
          api(goal ? `goals/${goal.id}` : "goals", goal ? "PUT" : "POST", {
            name,
            target: targetCents,
            saved: savedCents,
            account_id: account,
            target_date: date,
          }),
        );
      }}
    >
      <Field label="Name">
        <input className={INPUT} required maxLength={80} autoFocus value={name} onChange={(e) => setName(e.target.value)} />
      </Field>
      <Field label="Target amount">
        <input className={INPUT} inputMode="decimal" required value={target} onChange={(e) => setTarget(e.target.value)} />
      </Field>
      <Field label="Track progress with">
        <select className={INPUT} value={account} onChange={(e) => setAccount(e.target.value)}>
          <option value="">An amount I update myself</option>
          {data.accounts.map((a) => (
            <option key={a.id} value={a.id}>
              {a.name}&apos;s balance
            </option>
          ))}
        </select>
      </Field>
      {!account && (
        <Field label="Saved so far">
          <input className={INPUT} inputMode="decimal" value={saved} onChange={(e) => setSaved(e.target.value)} />
        </Field>
      )}
      <Field label="Target date (optional)">
        <input className={INPUT} type="date" value={date} onChange={(e) => setDate(e.target.value)} />
      </Field>
      <ErrorNote>{error}</ErrorNote>
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={!name.trim() || !targetCents || savedCents === null}>
          Save
        </Button>
        {goal && (
          <Button tone="danger" onClick={() => run(() => api(`goals/${goal.id}`, "DELETE"))}>
            Delete
          </Button>
        )}
        <Button tone="plain" onClick={onCancel}>
          Cancel
        </Button>
      </div>
    </form>
  );
}
