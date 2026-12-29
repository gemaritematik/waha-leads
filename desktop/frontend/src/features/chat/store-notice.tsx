// Tombol untuk menyalakan penyimpanan chat (store NOWEB) di nomor lama.

import { useState } from "react";
import { StoreDialog, storeEnabledText } from "@/components/store-dialog";
import { Button } from "@/components/ui/button";
import { api, type Account } from "@/lib/api";
import { useGuard } from "@/lib/session";

export function StoreNotice({ accounts, onDone }: { accounts: Account[]; onDone: () => void }) {
  const guard = useGuard();
  const [target, setTarget] = useState<Account | null>(null);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");

  async function enable(a: Account) {
    setTarget(null);
    setBusy(true);
    setMessage("");
    try {
      await guard(api.EnableChatStore(a.server, a.session));
      setMessage(storeEnabledText(a.session));
      onDone();
    } catch (e) {
      setMessage(String(e));
    } finally {
      setBusy(false);
    }
  }

  if (!accounts.length && !message) return null;
  return (
    <div className="shrink-0 space-y-2 border-b border-line px-3 py-2 text-sm">
      {message && <p role="status">{message}</p>}
      {accounts.map((a) => (
        <Button key={a.server + "/" + a.session} size="sm" disabled={busy} onClick={() => setTarget(a)}>
          Nyalakan penyimpanan chat {a.session}
        </Button>
      ))}
      <StoreDialog target={target} onClose={() => setTarget(null)} onConfirm={(a) => void enable(a)} />
    </div>
  );
}
