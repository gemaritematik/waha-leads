// Menu ChatGPT: cara menyambungkan dan daftar sambungan yang aktif.

import { useCallback, useEffect, useState } from "react";
import { CopyField } from "@/components/copy-field";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";
import { api, type ChatGPTConnection, type ChatGPTInfo } from "@/lib/api";
import { useGuard } from "@/lib/session";
import { formatDateTime, relativeTime } from "@/lib/utils";

const PROBLEM: Record<Exclude<ChatGPTInfo["status"], "ready">, string> = {
  disabled: "Konektor sedang dimatikan. Untuk menyalakannya, hapus CHATGPT_ENABLED=false dari .env di server, lalu buat ulang container.",
  unavailable: "Konektor belum bisa dipakai karena pengaturan server salah. Biasanya PUBLIC_URL bukan alamat https. Sebabnya tercatat di log server.",
};

export function ChatGPTPage() {
  const guard = useGuard();
  const [info, setInfo] = useState<ChatGPTInfo | null>(null);
  const [error, setError] = useState("");
  const [cutting, setCutting] = useState<ChatGPTConnection | null>(null);

  const load = useCallback(() => {
    guard(api.ChatGPTInfo())
      .then(setInfo)
      .catch((e) => setError(String(e)));
  }, [guard]);
  useEffect(load, [load]);

  async function disconnect(c: ChatGPTConnection) {
    setCutting(null);
    setError("");
    try {
      await guard(api.DisconnectChatGPT(c.id));
    } catch (e) {
      setError(String(e));
    }
    load();
  }

  return (
    <div className="flex h-full min-w-0 flex-col">
      <header className="flex items-center gap-3 border-b border-line px-4 pt-4 pb-3">
        <h1 className="text-xl font-semibold">ChatGPT</h1>
        <span className="text-ink-3">sambungkan ChatGPT ke data leads</span>
      </header>
      <div className="min-h-0 flex-1 overflow-y-auto p-4">
        <div className="max-w-[760px] space-y-4">
          {error && (
            <p role="alert" className="text-danger">
              {error}
            </p>
          )}
          {!info && !error && <p className="text-ink-3">Memuat…</p>}
          {info && info.status !== "ready" && <p className="rounded-md bg-warn-soft px-3 py-2 text-warn">{PROBLEM[info.status]}</p>}
          {info?.status === "ready" && (
            <>
              <section className="space-y-3 rounded-[7px] border border-line bg-surface p-4">
                <h2 className="font-semibold">Cara menyambungkan</h2>
                <CopyField label="URL server MCP" value={info.url} shown={info.url} copyLabel="Salin URL" />
                <ol className="list-decimal space-y-1 pl-5 text-ink-2">
                  <li>Di ChatGPT, buka Settings → Apps &amp; Connectors, lalu nyalakan Developer mode.</li>
                  <li>Klik Create, tempel URL di atas, dan pilih autentikasi OAuth.</li>
                  <li>Masuk dengan akun admin dashboard ini, lalu klik Izinkan.</li>
                </ol>
                <p className="text-ink-2">
                  ChatGPT bisa membaca chat, mengubah leads, mengirim WhatsApp, dan menambah atau menghapus nomor. Jangan matikan konfirmasi tool di ChatGPT, supaya kamu
                  selalu melihat pesan sebelum terkirim.
                </p>
              </section>

              <section className="rounded-[7px] border border-line bg-surface p-4">
                <h2 className="mb-2 font-semibold">Sambungan aktif</h2>
                {info.connections.length === 0 ? (
                  <p className="text-ink-3">Belum ada sambungan.</p>
                ) : (
                  <table className="w-full text-left">
                    <thead className="text-sm text-ink-3">
                      <tr>
                        <th className="py-1 font-medium">Aplikasi</th>
                        <th className="py-1 font-medium">Disambungkan</th>
                        <th className="py-1 font-medium">Terakhir dipakai</th>
                        <th />
                      </tr>
                    </thead>
                    <tbody>
                      {info.connections.map((c) => (
                        <tr key={c.id} className="border-t border-line">
                          <td className="py-2 pr-3 font-medium">{c.name || "Aplikasi tanpa nama"}</td>
                          <td className="py-2 pr-3 text-ink-2">{formatDateTime(c.created_at)}</td>
                          <td className="py-2 pr-3 text-ink-2">{c.last_used_at ? relativeTime(c.last_used_at) : "Belum pernah"}</td>
                          <td className="py-2 text-right">
                            <Button size="sm" variant="danger-outline" onClick={() => setCutting(c)}>
                              Putuskan
                            </Button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                )}
                <p className="mt-3 text-sm text-ink-3">Mengganti username atau password admin memutus semua sambungan.</p>
              </section>
            </>
          )}
        </div>
      </div>
      <Dialog open={!!cutting} onOpenChange={(open) => !open && setCutting(null)}>
        <DialogContent
          title={`Putuskan ${cutting?.name || "aplikasi ini"}?`}
          description="Aksesnya langsung berhenti. Untuk memakainya lagi, sambungkan ulang dari ChatGPT."
        >
          <div className="flex justify-end gap-2">
            <DialogClose asChild>
              <Button>Batal</Button>
            </DialogClose>
            <Button variant="danger" onClick={() => cutting && void disconnect(cutting)}>
              Putuskan
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </div>
  );
}
