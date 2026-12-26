"use client";

import { useState } from "react";
import { Button, CARD, ErrorNote, Field, INPUT, PAGE } from "@/components/app/ui";
import { api, errorText, type Overview, type SyncResult } from "@/lib/api";
import { ago } from "@/lib/format";

type Props = { data: Overview; onChanged: () => Promise<void>; onSignedOut: () => void };

export function Settings({ data, onChanged, onSignedOut }: Props) {
  const [error, setError] = useState("");
  const signOut = (path: string) =>
    api(path, "POST").then(onSignedOut, (e) => setError(errorText(e)));

  return (
    <main className={`${PAGE} grid items-start gap-6 lg:grid-cols-2`}>
      <Bank data={data} onChanged={onChanged} />
      <TwoFactor on={data.two_factor} onChanged={onChanged} />
      <section className={CARD}>
        <h2 className="mb-2 font-serif text-xl font-semibold">Your data</h2>
        <p className="mb-4 text-[14px] leading-[1.55] text-ink-muted">
          Download every transaction as a spreadsheet file.
        </p>
        <a
          href="/api/export.csv"
          download
          className="inline-block rounded-full border border-navy/20 px-5 py-2.5 text-[13.5px] font-semibold hover:border-gold"
        >
          Download CSV
        </a>
      </section>
      <section className={CARD}>
        <h2 className="mb-2 font-serif text-xl font-semibold">Signed-in devices</h2>
        <p className="mb-4 text-[14px] leading-[1.55] text-ink-muted">
          You stay signed in for up to 30 days, or 7 days without a visit.
        </p>
        <div className="flex flex-wrap gap-2">
          <Button tone="plain" onClick={() => signOut("logout")}>
            Sign out
          </Button>
          <Button tone="danger" onClick={() => signOut("logout-all")}>
            Sign out everywhere
          </Button>
        </div>
        <div className="mt-3 empty:hidden">
          <ErrorNote>{error}</ErrorNote>
        </div>
      </section>
    </main>
  );
}

function Bank({ data, onChanged }: { data: Overview; onChanged: () => Promise<void> }) {
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [result, setResult] = useState<SyncResult>();
  const [replacing, setReplacing] = useState(false);

  const run = async (what: string, call: () => Promise<SyncResult>) => {
    setBusy(what);
    setError("");
    try {
      setResult(await call());
      setToken("");
      setReplacing(false);
    } catch (e) {
      setError(errorText(e));
    }
    // Connecting can succeed even when the first sync fails, so always reload.
    await onChanged();
    setBusy("");
  };

  return (
    <section className={CARD}>
      <h2 className="mb-2 font-serif text-xl font-semibold">Bank connection</h2>
      <p className="mb-4 text-[14px] leading-[1.55] text-ink-muted">
        {data.demo
          ? "You're looking at sample data. Connect your bank through SimpleFIN, which gives read-only access and never shares your bank login."
          : `Connected through SimpleFIN. Last synced ${ago(data.last_sync)}.`}
      </p>
      {(data.demo || replacing) && (
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            run("connect", () => api("connect", "POST", { setup_token: token }));
          }}
        >
          <Field label="SimpleFIN setup token">
            <input
              className={INPUT}
              type="password"
              autoComplete="off"
              required
              value={token}
              onChange={(e) => setToken(e.target.value)}
            />
          </Field>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <Button type="submit" disabled={!!busy}>
              {busy === "connect" ? "Connecting…" : "Connect"}
            </Button>
            <a
              className="text-[13.5px] font-semibold underline"
              href="https://bridge.simplefin.org/simplefin/create"
              target="_blank"
              rel="noreferrer"
            >
              Get a setup token
            </a>
          </div>
        </form>
      )}
      {!data.demo && !replacing && (
        <div className="flex flex-wrap gap-2">
          <Button disabled={!!busy} onClick={() => run("sync", () => api("sync", "POST"))}>
            {busy ? "Syncing…" : "Sync now"}
          </Button>
          <Button tone="plain" onClick={() => setReplacing(true)}>
            Use a new token
          </Button>
        </div>
      )}
      <div aria-live="polite" className="mt-3 flex flex-col gap-2 text-[14px] empty:hidden">
        <ErrorNote>{error}</ErrorNote>
        {result && !error && (
          <p>
            Synced {result.accounts} accounts and {result.transactions} transactions.
          </p>
        )}
        {result?.warnings.map((w) => <ErrorNote key={w}>{w}</ErrorNote>)}
      </div>
    </section>
  );
}

function TwoFactor({ on, onChanged }: { on: boolean; onChanged: () => Promise<void> }) {
  const [setup, setSetup] = useState<{ secret: string; uri: string; qr: string }>();
  const [open, setOpen] = useState(false);
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [error, setError] = useState("");

  const start = async () => {
    setError("");
    try {
      if (!on) setSetup(await api("two-factor/setup", "POST"));
      setOpen(true);
    } catch (e) {
      setError(errorText(e));
    }
  };
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await api(`two-factor/${on ? "disable" : "enable"}`, "POST", { password, code });
      setOpen(false);
      setSetup(undefined);
      setError("");
      await onChanged();
    } catch (err) {
      setError(errorText(err));
    }
    setPassword("");
    setCode("");
  };

  return (
    <section className={CARD}>
      <h2 className="mb-2 font-serif text-xl font-semibold">Two-factor sign-in</h2>
      <p className="mb-4 text-[14px] leading-[1.55] text-ink-muted">
        {on
          ? "On. Signing in needs your password and a code from your authenticator app."
          : "Off. Turn it on so a stolen password isn't enough to see your money."}
      </p>
      {!open ? (
        <Button tone={on ? "plain" : "navy"} onClick={start}>
          {on ? "Turn off" : "Turn on"}
        </Button>
      ) : (
        <form onSubmit={submit} className="flex flex-col gap-3.5">
          {setup && !on && (
            <div className="flex flex-col gap-3 text-[14px]">
              <p>Scan this with your authenticator app, then enter the code it shows.</p>
              {/* A data: URL, so there is nothing for next/image to optimize. */}
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src={setup.qr} alt="QR code for your authenticator app" className="size-44 [image-rendering:pixelated]" />
              <p className="text-[13px] text-ink-muted">
                On this phone? <a className="font-semibold underline" href={setup.uri}>Open your authenticator app</a>,
                or type this key: <code className="break-all text-navy">{setup.secret}</code>
              </p>
            </div>
          )}
          <Field label="Password">
            <input
              className={INPUT}
              type="password"
              autoComplete="current-password"
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          <Field label="6-digit code">
            <input
              className={INPUT}
              inputMode="numeric"
              autoComplete="one-time-code"
              required
              maxLength={7}
              value={code}
              onChange={(e) => setCode(e.target.value)}
            />
          </Field>
          <div className="flex flex-wrap gap-2">
            <Button type="submit" tone={on ? "danger" : "navy"}>
              {on ? "Turn off" : "Turn on"}
            </Button>
            <Button tone="plain" onClick={() => setOpen(false)}>
              Cancel
            </Button>
          </div>
        </form>
      )}
      <div className="mt-3 empty:hidden">
        <ErrorNote>{error}</ErrorNote>
      </div>
    </section>
  );
}
