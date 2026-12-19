"use client";

import { useState } from "react";
import { useT } from "../../i18n";
import { api } from "@multica/core/api";
import type { MemberWithUser } from "@multica/core/types";
import type { KunMemberPasswordReset as ResetResult } from "@multica/core/api/kun-password";
import { Button } from "@multica/ui/components/ui/button";
import { Input } from "@multica/ui/components/ui/input";
import { Label } from "@multica/ui/components/ui/label";
import { Dialog, DialogTrigger, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter } from "@multica/ui/components/ui/dialog";
import { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } from "@multica/ui/components/ui/select";
import { useKunPasswordConfig } from "../../auth/kun-password-form";

export function KunMemberPasswordReset({ workspaceID, members, actor }: {
  workspaceID: string; members: MemberWithUser[]; actor: MemberWithUser | null;
}) {
  const { t } = useT("kun-password");
  const config = useKunPasswordConfig();
  const [open, setOpen] = useState(false);
  const [memberID, setMemberID] = useState<string | null>(null);
  const [result, setResult] = useState<ResetResult | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  if (!config?.password_auth || !actor || !["owner", "admin"].includes(actor.role)) return null;
  const choices = members.filter((m) => m.user_id !== actor.user_id && (actor.role === "owner" || m.role === "member"));
  const items = choices.map((m) => ({ value: m.id, label: `${m.name} (${m.email})` }));

  async function reset() {
    if (!memberID || busy) return;
    setBusy(true);
    setError("");
    try {
      setResult(await api.kunResetMemberPassword(workspaceID, memberID));
    } catch (err) {
      setError(err instanceof Error ? err.message : t(($) => $.reset_failed));
    } finally { setBusy(false); }
  }

  return <Dialog open={open} onOpenChange={(next) => {
    if (busy) return;
    setOpen(next); setResult(null); setMemberID(null); setError("");
  }}>
    <DialogTrigger render={<Button variant="outline" />}>{t(($) => $.reset_member)}</DialogTrigger>
    <DialogContent>
      <DialogHeader>
        <DialogTitle>{result ? t(($) => $.temporary) : t(($) => $.reset_member)}</DialogTitle>
        <DialogDescription>{result
          ? t(($) => $.private_delivery)
          : t(($) => $.reset_description)}</DialogDescription>
      </DialogHeader>
      {result ? <div className="space-y-2">
        <p>{result.username}</p>
        <Label htmlFor="kun-temp-password">{t(($) => $.temporary)}</Label>
        <Input id="kun-temp-password" readOnly value={result.temporary_password} onFocus={(e) => e.target.select()} />
      </div> : <div className="space-y-2">
        <Label htmlFor="kun-reset-member">{t(($) => $.member)}</Label>
        <Select items={items} value={memberID} onValueChange={setMemberID} disabled={busy}>
          <SelectTrigger id="kun-reset-member" aria-label={t(($) => $.member)} className="w-full"><SelectValue placeholder={t(($) => $.select_member)} /></SelectTrigger>
          <SelectContent>{items.map((item) => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}</SelectContent>
        </Select>
      </div>}
      {error && <p role="alert" className="text-destructive">{error}</p>}
      <DialogFooter>
        <Button variant="outline" disabled={busy} onClick={() => { setOpen(false); setResult(null); }}>{result ? t(($) => $.done) : t(($) => $.cancel)}</Button>
        {!result && <Button disabled={!memberID || busy} aria-busy={busy} onClick={() => void reset()}>{busy ? t(($) => $.busy) : t(($) => $.reset)}</Button>}
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}
