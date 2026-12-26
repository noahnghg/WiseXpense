"use client";

import { useState } from "react";
import { Button, ErrorNote, Field, INPUT } from "@/components/app/ui";
import { Logo } from "@/components/Logo";
import { api, ApiError, errorText } from "@/lib/api";

export function SignIn({ onSignedIn }: { onSignedIn: () => void }) {
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api("login", "POST", { password, code });
      onSignedIn();
    } catch (err) {
      setCode("");
      if (err instanceof ApiError && err.code === "code_required") setNeedsCode(true);
      else setError(errorText(err));
      setBusy(false);
    }
  };

  return (
    <main className="grid min-h-screen place-items-center bg-navy px-5">
      <form onSubmit={submit} className="w-full max-w-[380px] rounded-[22px] bg-panel p-7 sm:p-9">
        <Logo size={34} wordmark={24} />
        <h1 className="mt-7 mb-5 font-serif text-[28px] leading-tight font-medium">Welcome back.</h1>
        <div className="flex flex-col gap-4">
          {/* Lets password managers file the login under a name. */}
          <input type="text" name="username" autoComplete="username" value="wisexpense" readOnly hidden />
          <Field label="Password">
            <input
              className={INPUT}
              type="password"
              name="password"
              autoComplete="current-password"
              autoFocus
              required
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </Field>
          {needsCode && (
            <Field label="Code from your authenticator app">
              <input
                className={INPUT}
                name="code"
                inputMode="numeric"
                autoComplete="one-time-code"
                autoFocus
                required
                maxLength={7}
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
            </Field>
          )}
          <ErrorNote>{error}</ErrorNote>
          <Button type="submit" disabled={busy}>
            {busy ? "Signing in…" : "Sign in"}
          </Button>
        </div>
      </form>
    </main>
  );
}
