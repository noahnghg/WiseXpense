import clsx from "clsx";
import type { ButtonHTMLAttributes, ReactNode } from "react";

export const PAGE = "mx-auto max-w-[1180px] px-5 pt-8 pb-20 sm:px-11 sm:pt-10";
export const CARD =
  "card-lift min-w-0 rounded-[20px] border border-navy/9 bg-panel px-5 py-5 sm:px-[26px] sm:py-6";
export const INPUT =
  "w-full min-w-0 rounded-xl border border-navy/20 bg-white px-3.5 py-2.5 text-base text-navy focus:border-gold focus:outline-2 focus:outline-gold/40";

export function Button({
  tone = "navy",
  className,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { tone?: "navy" | "plain" | "danger" }) {
  return (
    <button
      type="button"
      className={clsx(
        "cursor-pointer rounded-full border px-5 py-2.5 text-[13.5px] font-semibold transition-colors disabled:cursor-default disabled:opacity-50",
        tone === "navy" && "border-navy bg-navy text-cream hover:bg-navy/88",
        tone === "plain" && "border-navy/20 bg-transparent text-navy hover:border-gold",
        tone === "danger" && "border-danger/40 bg-transparent text-danger hover:bg-danger/5",
        className,
      )}
      {...props}
    />
  );
}

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block text-[13px] font-semibold text-ink-soft">
      <span className="mb-1.5 block">{label}</span>
      {children}
    </label>
  );
}

export function Stat({ label, value, accent }: { label: string; value: string; accent?: string }) {
  return (
    <div>
      <div className="mb-1 text-[11.5px] font-bold tracking-[.14em] text-ink-muted uppercase">
        {label}
      </div>
      <div className="font-serif text-[32px] leading-tight font-medium sm:text-[38px]" style={{ color: accent }}>
        {value}
      </div>
    </div>
  );
}

export function Bar({ pct, color, label }: { pct: number; color: string; label: string }) {
  const p = Math.max(0, Math.min(100, pct));
  return (
    <div
      role="progressbar"
      aria-label={label}
      aria-valuenow={Math.round(p)}
      aria-valuemin={0}
      aria-valuemax={100}
      className="h-[8px] overflow-hidden rounded-full bg-navy/8"
    >
      <div className="h-full rounded-full" style={{ width: `${p}%`, background: color }} />
    </div>
  );
}

export function ErrorNote({ children }: { children: ReactNode }) {
  if (!children) return null;
  return (
    <p role="alert" className="rounded-xl border border-danger/30 bg-[#FBEFEF] px-4 py-3 text-[14px] text-[#B0322F]">
      {children}
    </p>
  );
}
