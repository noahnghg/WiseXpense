"use client";

import { useState } from "react";
import { Bar, Button, CARD, ErrorNote, Field, INPUT, PAGE, Stat } from "@/components/app/ui";
import { api, errorText, type Budget, type Overview } from "@/lib/api";
import { money, parseMoney } from "@/lib/format";
import { budgetTone } from "@/lib/tone";

export function Budgets({
  data,
  currency,
  onChanged,
}: {
  data: Overview;
  currency: string;
  onChanged: () => Promise<void>;
}) {
  const [error, setError] = useState("");
  const cap = data.budgets.reduce((n, b) => n + b.cap, 0);
  const spent = data.budgets.reduce((n, b) => n + b.spent, 0);
  const free = data.category_names.filter(
    (c) => c !== "Income" && c !== "Transfer" && !data.budgets.some((b) => b.category === c),
  );

  const save = async (category: string, amount: number) => {
    try {
      await api("budgets", "PUT", { category, cap: amount });
      setError("");
      await onChanged();
      return true;
    } catch (e) {
      setError(errorText(e));
      return false;
    }
  };

  return (
    <main className={PAGE}>
      {cap > 0 && (
        <div className="mb-8 flex flex-wrap gap-x-12 gap-y-4">
          <Stat label="Budgeted" value={money(cap, currency, cap % 100 === 0)} />
          <Stat label="Spent so far" value={money(spent, currency)} />
          <Stat
            label={spent > cap ? "Over" : "Left"}
            value={money(Math.abs(cap - spent), currency)}
            accent={spent > cap ? "#DC322F" : "#8F6C00"}
          />
        </div>
      )}
      <ErrorNote>{error}</ErrorNote>
      <div className="mt-4 grid items-start gap-6 md:grid-cols-2 lg:grid-cols-3">
        {data.budgets.map((b) => (
          <BudgetCard key={`${b.category}-${b.cap}`} budget={b} currency={currency} onSave={save} />
        ))}
        {free.length > 0 && <NewBudget key={free.join()} categories={free} data={data} currency={currency} onSave={save} />}
      </div>
    </main>
  );
}

type Save = (category: string, cap: number) => Promise<boolean>;

function BudgetCard({ budget: b, currency, onSave }: { budget: Budget; currency: string; onSave: Save }) {
  const [editing, setEditing] = useState(false);
  const [amount, setAmount] = useState(String(b.cap / 100));
  const pct = (b.spent / b.cap) * 100;
  const tone = budgetTone(pct > 100 ? "over" : pct >= 85 ? "near" : "fine");
  const cents = parseMoney(amount);

  return (
    <section className={`${CARD} flex flex-col gap-3.5`}>
      <div className="flex items-baseline justify-between gap-3">
        <h2 className="text-[15px] font-bold">{b.category}</h2>
        <span className="text-[13px] font-bold" style={{ color: tone.left }}>
          {money(Math.abs(b.cap - b.spent), currency)} {b.spent > b.cap ? "over" : "left"}
        </span>
      </div>
      <div className="font-serif text-[32px] leading-none font-medium">
        {money(b.spent, currency)}{" "}
        <span className="text-base text-ink-muted">of {money(b.cap, currency, b.cap % 100 === 0)}</span>
      </div>
      <Bar pct={pct} color={tone.bar} label={`${b.category} budget used`} />
      {editing ? (
        <form
          className="flex flex-col gap-3"
          onSubmit={async (e) => {
            e.preventDefault();
            if (cents && (await onSave(b.category, cents))) setEditing(false);
          }}
        >
          <Field label="Monthly amount">
            <input className={INPUT} inputMode="decimal" autoFocus value={amount} onChange={(e) => setAmount(e.target.value)} />
          </Field>
          <div className="flex flex-wrap gap-2">
            <Button type="submit" disabled={!cents}>
              Save
            </Button>
            <Button tone="danger" onClick={() => onSave(b.category, 0)}>
              Remove
            </Button>
            <Button tone="plain" onClick={() => setEditing(false)}>
              Cancel
            </Button>
          </div>
        </form>
      ) : (
        <button
          type="button"
          className="cursor-pointer self-start text-[13.5px] font-semibold text-ink-muted underline hover:text-navy"
          onClick={() => setEditing(true)}
        >
          Edit
        </button>
      )}
    </section>
  );
}

function NewBudget({
  categories,
  data,
  currency,
  onSave,
}: {
  categories: string[];
  data: Overview;
  currency: string;
  onSave: Save;
}) {
  const [category, setCategory] = useState(
    data.categories.find((c) => categories.includes(c.category))?.category ?? categories[0],
  );
  const [amount, setAmount] = useState("");
  const cents = parseMoney(amount);
  const spent = data.categories.find((c) => c.category === category)?.spent ?? 0;

  return (
    <form
      className="flex flex-col gap-3.5 rounded-[20px] border-2 border-dashed border-navy/20 px-5 py-5 sm:px-[26px]"
      onSubmit={(e) => {
        e.preventDefault();
        if (cents) onSave(category, cents);
      }}
    >
      <h2 className="text-[15px] font-bold">Add a budget</h2>
      <Field label="Category">
        <select className={INPUT} value={category} onChange={(e) => setCategory(e.target.value)}>
          {categories.map((c) => (
            <option key={c}>{c}</option>
          ))}
        </select>
      </Field>
      <Field label="Monthly amount">
        <input
          className={INPUT}
          inputMode="decimal"
          placeholder="200"
          value={amount}
          onChange={(e) => setAmount(e.target.value)}
        />
      </Field>
      <p className="text-[13px] text-ink-muted">{money(spent, currency)} spent there so far this month.</p>
      <Button type="submit" disabled={!cents}>
        Add budget
      </Button>
    </form>
  );
}
