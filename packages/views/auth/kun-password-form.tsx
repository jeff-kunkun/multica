"use client";

import { useEffect, useState, type ReactNode, type FormEvent } from "react";
import { useT } from "../i18n";
import { useQueryClient } from "@tanstack/react-query";
import { useAuthStore } from "@multica/core/auth";
import { useConfigStore } from "@multica/core/config";
import { api } from "@multica/core/api";
import { workspaceKeys } from "@multica/core/workspace/queries";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import { Label } from "@multica/ui/components/ui/label";
import { Card, CardHeader, CardTitle, CardContent, CardFooter } from "@multica/ui/components/ui/card";
import { kunPasswordAPI, type KunPasswordConfig } from "./kun-password-api";

export function useKunPasswordConfig() {
  const [config, setConfig] = useState<KunPasswordConfig | null>(null);
  useEffect(() => {
    let active = true;
    // Older official servers return 404 and keep the official form. A failed
    // request leaves that form available and can be retried by reloading.
    void kunPasswordAPI.config().then((value) => { if (active) setConfig(value); }).catch(() => {});
    return () => { active = false; };
  }, []);
  return config;
}

interface Props {
  config: KunPasswordConfig;
  logo?: ReactNode;
  extra?: ReactNode;
  onSuccess: () => void;
  onTokenObtained?: () => void;
  onGoogleLogin?: () => void;
  onCliToken?: (token: string) => void;
}

/** Shared web/Desktop form. CLI authorization remains in the official page. */
export function KunPasswordForm({ config, logo, extra, onSuccess, onTokenObtained, onGoogleLogin, onCliToken }: Props) {
  const { t } = useT("kun-password");
  const qc = useQueryClient();
  const allowSignup = useConfigStore((s) => s.allowSignup);
  const expired = useAuthStore((s) => s.expired);
  const [mode, setMode] = useState<"login" | "signup" | "reset">("login");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [email, setEmail] = useState("");
  const [totp, setTotp] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const title = mode === "login" ? t(($) => $.login) : mode === "signup" ? t(($) => $.signup) : t(($) => $.reset);
  const needsTotp = mode === "reset" || (mode === "signup" && config.signup_totp_required);

  function changeMode(next: typeof mode) {
    setMode(next); setError(""); setNotice(""); setPassword(""); setConfirm(""); setTotp("");
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy) return;
    setError(""); setNotice("");
    if (mode !== "login" && password !== confirm) { setError(t(($) => $.mismatch)); return; }
    if (mode !== "login" && (Array.from(password.trim()).length < 8 || new TextEncoder().encode(password.trim()).length > 72)) {
      setError(t(($) => $.bounds)); return;
    }
    setBusy(true);
    try {
      if (mode === "reset") {
        await kunPasswordAPI.reset(username.trim(), password, totp.trim());
        changeMode("login");
        setNotice(t(($) => $.reset_done));
        return;
      }
      const response = mode === "signup"
        ? await kunPasswordAPI.signup(username.trim(), password, email.trim(), totp.trim())
        : await kunPasswordAPI.login(username.trim(), password);
      if (onCliToken) {
        localStorage.setItem("multica_token", response.token);
        api.setToken(response.token);
        onTokenObtained?.();
        onCliToken(response.token);
        return;
      }
      useAuthStore.getState().acceptKunPasswordSession(response);
      const workspaces = await api.listWorkspaces();
      qc.setQueryData(workspaceKeys.list(), workspaces);
      onTokenObtained?.();
      onSuccess();
    } catch (err) {
      setError(err instanceof Error ? err.message : t(($) => $.login_failed));
    } finally { setBusy(false); }
  }

  return <div className="flex min-h-svh items-center justify-center">
    <Card className="w-full max-w-sm">
      <CardHeader className="text-center">
        {logo && <div className="mx-auto mb-4">{logo}</div>}
        <CardTitle>{title}</CardTitle>
      </CardHeader>
      <CardContent>
        {expired && <p role="status">{t(($) => $.expired)}</p>}
        <form onSubmit={submit} className="space-y-4">
          <div className="space-y-2"><Label htmlFor="kun-username">{t(($) => $.username)}</Label>
            <Input id="kun-username" autoComplete="username" autoFocus required value={username} onChange={(e) => setUsername(e.target.value)} /></div>
          <div className="space-y-2"><Label htmlFor="kun-password">{mode === "reset" ? t(($) => $.new_password) : t(($) => $.password)}</Label>
            <Input id="kun-password" type="password" autoComplete={mode === "login" ? "current-password" : "new-password"} required value={password} onChange={(e) => setPassword(e.target.value)} /></div>
          {mode !== "login" && <div className="space-y-2"><Label htmlFor="kun-confirm">{t(($) => $.confirm)}</Label>
            <Input id="kun-confirm" type="password" autoComplete="new-password" required value={confirm} onChange={(e) => setConfirm(e.target.value)} /></div>}
          {mode === "signup" && <div className="space-y-2"><Label htmlFor="kun-email">{t(($) => $.email)}</Label>
            <Input id="kun-email" type="email" autoComplete="email" value={email} onChange={(e) => setEmail(e.target.value)} /></div>}
          {needsTotp && <div className="space-y-2"><Label htmlFor="kun-totp">{t(($) => $.totp)}</Label>
            <Input id="kun-totp" inputMode="numeric" autoComplete="one-time-code" pattern="[0-9]{6}" maxLength={6} required value={totp} onChange={(e) => setTotp(e.target.value)} /></div>}
          {error && <p role="alert" className="text-destructive">{error}</p>}
          {notice && <p role="status">{notice}</p>}
          <Button type="submit" className="w-full" disabled={busy || !username.trim() || !password}>{busy ? t(($) => $.busy) : title}</Button>
        </form>
      </CardContent>
      <CardFooter className="flex flex-col gap-3">
        {mode === "login" ? <>
          {allowSignup && <Button variant="ghost" disabled={busy} onClick={() => changeMode("signup")}>{t(($) => $.signup)}</Button>}
          {config.password_reset && <Button variant="ghost" disabled={busy} onClick={() => changeMode("reset")}>{t(($) => $.forgot)}</Button>}
          {onGoogleLogin && <Button variant="outline" disabled={busy} onClick={onGoogleLogin}>{t(($) => $.google)}</Button>}
        </> : <Button variant="ghost" disabled={busy} onClick={() => changeMode("login")}>{t(($) => $.back)}</Button>}
        {extra}
      </CardFooter>
    </Card>
  </div>;
}
