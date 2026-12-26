/** Typed client for the Go server's JSON API. Money is integer cents. */

export type Overview = {
  demo: boolean;
  last_sync: string;
  ai: boolean;
  two_factor: boolean;
  accounts: Account[];
  /** Oldest first; the last entry is the current month. */
  months: { month: string; income: number; spent: number }[];
  /** This month's spending, largest first. */
  categories: { category: string; spent: number; count: number }[];
  budgets: Budget[];
  goals: Goal[];
  category_names: string[];
};

export type Account = {
  id: string;
  name: string;
  institution: string;
  currency: string;
  balance: number;
  available: number;
  as_of: string;
};

export type Budget = { category: string; cap: number; spent: number };

export type Goal = {
  id: number;
  name: string;
  target: number;
  saved: number;
  account_id: string;
  target_date: string;
};

export type Transaction = {
  id: string;
  account_id: string;
  posted: string;
  amount: number;
  merchant: string;
  description: string;
  category: string;
  source: "rules" | "claude" | "user";
};

export type Insights = {
  source: string;
  insights: { title: string; body: string; tone: "positive" | "caution" | "alert" }[];
};

export type Recurring = {
  monthly_total: number;
  charges: {
    merchant: string;
    category: string;
    cadence: string;
    amount: number;
    next: string;
  }[];
};

export type SyncResult = { accounts: number; transactions: number; warnings: string[] };

export class ApiError extends Error {
  constructor(
    public code: string,
    message: string,
  ) {
    super(message);
  }
}

export async function api<T>(path: string, method = "GET", body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/api/${path}`, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("offline", "Can't reach the server. Check your connection.");
  }
  // The public showcase has these pages but no server behind them.
  if (!res.headers.get("Content-Type")?.startsWith("application/json")) {
    throw new ApiError("no_server", "There is no WiseXpense server at this address.");
  }
  const data = await res.json();
  if (!res.ok) throw new ApiError(data.code, data.message);
  return data as T;
}

export const errorText = (e: unknown) =>
  e instanceof Error ? e.message : "Something went wrong.";
