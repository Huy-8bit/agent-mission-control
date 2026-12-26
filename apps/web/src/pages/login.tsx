import { useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useRef, useState } from "react";
import { Navigate, useNavigate, useSearchParams } from "react-router";
import { api, ApiError } from "@/api/client";
import { errorText, useMe } from "@/api/queries";
import { Button } from "@/components/ui/button";
import { Field, Input } from "@/components/ui/input";
import { useDocumentTitle } from "@/lib/hooks";
import { tx } from "@/lib/i18n";

/** Only paths inside this app, so that a crafted link cannot send the user elsewhere after login. */
export function safeNext(next: string | null): string {
  return next && /^\/(?![/\\])/.test(next) && !next.startsWith("/login") ? next : "/overview";
}

/** Takes `#code=…` from the address and removes it there, so it does not stay in the history. */
export function takeCode(): string | null {
  const code = new URLSearchParams(window.location.hash.slice(1)).get("code");
  if (window.location.hash) window.history.replaceState(window.history.state, "", window.location.pathname + window.location.search);
  return code;
}

export function LoginPage() {
  useDocumentTitle(tx("Sign in"));
  const [secret, setSecret] = useState("");
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const qc = useQueryClient();
  const next = safeNext(params.get("next"));
  const me = useMe().data;
  const login = useCallback(async (value: string) => {
    setBusy(true);
    setError(undefined);
    try {
      const me = await api.post("/auth/login", { body: { secret: value } });
      qc.clear();
      qc.setQueryData(["me"], me);
      void navigate(next, { replace: true });
    } catch (e) {
      setError(e instanceof ApiError && e.status === 401 ? tx("This code or token is not valid. Codes work once and for five minutes.") : errorText(e));
      setBusy(false);
    }
  }, [navigate, next, qc]);
  const started = useRef(false);
  useEffect(() => {
    if (started.current) return;
    started.current = true;
    const code = takeCode();
    if (code) void login(code);
  }, [login]);
  if (me && !me.login_required) return <Navigate to={next} replace />;
  return (
    <main className="flex min-h-full items-center justify-center p-6">
      <form className="w-full max-w-84" onSubmit={(e) => { e.preventDefault(); if (secret.trim()) void login(secret.trim()); }}>
        <h1 className="text-xl font-semibold tracking-[-0.015em]">Mission Control</h1>
        <p className="mt-1 mb-5 text-ink-2">{tx("Run")} <code className="mono rounded-sm border bg-surface px-1 py-0.5 text-ink">amc login</code> {tx("in a terminal. It opens this page and signs you in, or prints a code to paste here.")}</p>
        <Field label={tx("One-time code or token")} error={error}>
          {(p) => <Input {...p} type="password" autoFocus autoComplete="off" spellCheck={false} className="mono h-8" value={secret} onChange={(e) => setSecret(e.target.value)} disabled={busy} />}
        </Field>
        <Button type="submit" variant="primary" size="lg" className="mt-3 w-full" disabled={busy || !secret.trim()}>{busy ? tx("Signing in") : tx("Sign in")}</Button>
      </form>
    </main>
  );
}
