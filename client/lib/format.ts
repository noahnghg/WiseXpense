/** "$1,234.56", with a real minus sign. Pass whole to drop the cents. */
export function money(cents: number, currency = "USD", whole = false) {
  const digits = whole ? 0 : 2;
  return new Intl.NumberFormat("en", {
    style: "currency",
    currency: /^[A-Za-z]{3}$/.test(currency) ? currency : "USD",
    currencyDisplay: "narrowSymbol",
    minimumFractionDigits: digits,
    maximumFractionDigits: digits,
  })
    .format(cents / 100)
    .replace("-", "−");
}

/** Cents from what someone typed, or null if it isn't an amount. */
export function parseMoney(text: string): number | null {
  const t = text.replace(/[$,\s]/g, "");
  return /^\d+(\.\d{1,2})?$/.test(t) ? Math.round(Number(t) * 100) : null;
}

/** "2026-12" → "December" (or "Dec"). */
export function monthName(ym: string, style: "long" | "short" = "long") {
  const [y, m] = ym.split("-").map(Number);
  return new Date(y, m - 1, 1).toLocaleDateString("en", { month: style });
}

export function dayLabel(iso: string) {
  const d = new Date(iso);
  const today = new Date();
  const yesterday = new Date();
  yesterday.setDate(today.getDate() - 1);
  const label = d.toLocaleDateString("en", {
    weekday: "long",
    month: "long",
    day: "numeric",
    year: d.getFullYear() === today.getFullYear() ? undefined : "numeric",
  });
  if (d.toDateString() === today.toDateString()) return `Today · ${label}`;
  if (d.toDateString() === yesterday.toDateString()) return `Yesterday · ${label}`;
  return label;
}

export function shortDate(iso: string) {
  // A bare date is a calendar day, not midnight UTC.
  const d = new Date(iso.length === 10 ? `${iso}T00:00` : iso);
  return d.toLocaleDateString("en", { month: "short", day: "numeric", year: "numeric" });
}

export function ago(iso: string) {
  if (!iso) return "never";
  const min = Math.round((Date.now() - new Date(iso).getTime()) / 60000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} min ago`;
  if (min < 48 * 60) return `${Math.round(min / 60)} h ago`;
  return `${Math.round(min / 1440)} days ago`;
}
