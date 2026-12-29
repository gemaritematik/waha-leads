// "Balas dengan AI": AI menjawab pesan pelanggan yang belum dijawab sekarang
// juga. Teksnya ditunjukkan dulu dan baru dikirim setelah disetujui.

import { Sparkles } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { HANDLER_CHANGED } from "@/components/handler";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent } from "@/components/ui/dialog";
import { api, errorText, type HandlerRef, type RetryPreview } from "@/lib/api";
import { useGuard } from "@/lib/session";

/** Pasang dengan key per pesan terakhir, supaya keadaannya mulai lagi di pesan baru. */
export function AnswerNow({ target, name, onSent }: { target: HandlerRef; name: string; /** Muat ulang ruang chat. */ onSent: () => void }) {
  const guard = useGuard();
  const [state, setState] = useState<"idle" | "writing" | "sending">("idle");
  const [preview, setPreview] = useState<RetryPreview | null>(null);
  const [error, setError] = useState("");
  const timers = useRef<number[]>([]);
  const alive = useRef(true);
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      timers.current.forEach((t) => clearTimeout(t));
    };
  }, []);

  async function write() {
    setState("writing");
    setError("");
    try {
      const p = await guard(api.AnswerWithAI(target, ""));
      if (alive.current) setPreview(p);
    } catch (e) {
      if (alive.current) setError(errorText(e));
    } finally {
      if (alive.current) setState("idle");
    }
  }

  async function send(code: string) {
    setPreview(null);
    setState("sending");
    try {
      await guard(api.AnswerWithAI(target, code));
      // Dikirim di latar; hasilnya terlihat di chat. Kalau gagal, tombolnya kembali.
      const later = (ms: number, fn: () => void) => timers.current.push(window.setTimeout(fn, ms));
      for (const ms of [2000, 5000, 9000]) {
        later(ms, () => {
          onSent();
          window.dispatchEvent(new Event(HANDLER_CHANGED));
        });
      }
      later(20_000, () => setState("idle"));
    } catch (e) {
      if (!alive.current) return;
      setError(errorText(e));
      setState("idle");
    }
  }

  const ready = !!preview?.confirm_code;
  const open = !!preview || !!error;
  return (
    <>
      <Button size="sm" className="ml-auto shrink-0" disabled={state !== "idle"} onClick={() => void write()} title="AI menjawab pesan yang belum dibalas. Teksnya ditunjukkan dulu.">
        <Sparkles />
        {state === "writing" ? "AI menulis…" : state === "sending" ? "Mengirim…" : "Balas dengan AI"}
      </Button>
      <Dialog
        open={open}
        onOpenChange={(o) => {
          if (o) return;
          setPreview(null);
          setError("");
        }}
      >
        {open && (
          <DialogContent
            className="w-[520px]"
            title={`Balas ${name} dengan AI`}
            description={error ? "Belum bisa dibalas AI." : ready ? "AI sudah menulis balasan. Belum dikirim." : "AI tidak bisa menjawab ini. Balas sendiri di chat."}
          >
            {preview?.incoming && (
              <p className="mb-2 max-h-32 overflow-y-auto border-l-2 border-line-strong pl-2 break-words whitespace-pre-wrap text-ink-2">{preview.incoming}</p>
            )}
            {preview?.reply && <p className="max-h-60 overflow-y-auto break-words whitespace-pre-wrap">{preview.reply}</p>}
            {!ready && <p className="text-warn">{error || preview?.error || preview?.result}</p>}
            <div className="mt-3 flex justify-end gap-2">
              <DialogClose asChild>
                <Button>{ready ? "Batal" : "Tutup"}</Button>
              </DialogClose>
              {ready && (
                <Button variant="primary" onClick={() => void send(preview.confirm_code!)}>
                  Kirim
                </Button>
              )}
            </div>
          </DialogContent>
        )}
      </Dialog>
    </>
  );
}
