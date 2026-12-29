// Isi percakapan: gelembung pesan dengan pemisah tanggal, ikut gulir ke bawah.

import { useEffect, useRef, type MutableRefObject } from "react";
import type { InboxMessage } from "@/lib/api";
import { Bubble } from "./bubble";
import type { MediaSource } from "./media";
import { senderName } from "./identity";
import { dayLabel, dayOf } from "./time";

export function MessageList({
  messages,
  source,
  contact,
  group = false,
  loading,
  error,
  stick,
}: {
  messages: InboxMessage[];
  /** Chat yang dibuka, untuk mengambil media pesannya. */
  source: MediaSource;
  /** Nama kontak, untuk kutipan. */
  contact: string;
  /** Grup: tampilkan nama pengirim di awal tiap rangkaian pesannya. */
  group?: boolean;
  loading: boolean;
  error: string;
  /** true = posisi gulir sedang di bawah, jadi ikut turun saat ada pesan baru. */
  stick: MutableRefObject<boolean>;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const content = useRef<HTMLDivElement>(null);

  // Gulir ke bawah saat chat dibuka atau pesan baru masuk (kalau memang di bawah).
  useEffect(() => {
    const el = scroller.current;
    if (el && stick.current) el.scrollTop = el.scrollHeight;
  }, [messages, stick]);

  // Gambar yang selesai dimuat menambah tinggi: tetap di bawah kalau memang di bawah.
  useEffect(() => {
    const el = scroller.current;
    if (!el || !content.current) return;
    const ro = new ResizeObserver(() => {
      if (stick.current) el.scrollTop = el.scrollHeight;
    });
    ro.observe(content.current);
    return () => ro.disconnect();
  }, [stick]);

  return (
    <div
      ref={scroller}
      onScroll={(e) => {
        const el = e.currentTarget;
        stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 120;
      }}
      className="min-h-0 flex-1 overflow-y-auto border-l border-line bg-paper py-3"
      style={{
        backgroundImage: "radial-gradient(var(--color-line) 1px, transparent 1px)",
        backgroundSize: "20px 20px",
      }}
    >
      {loading && !messages.length && <div className="py-10 text-center text-ink-3">Memuat percakapan…</div>}
      {error && <div className="mx-auto my-4 w-fit rounded-[6px] bg-danger-soft px-3 py-1.5 text-danger">{error}</div>}
      {!loading && !error && !messages.length && (
        <div className="py-10 text-center text-ink-3">Belum ada pesan di chat ini.</div>
      )}
      <div ref={content}>
      {messages.map((m, i) => {
        const prev = messages[i - 1];
        const newDay = !prev || dayOf(prev.ts) !== dayOf(m.ts);
        const first = newDay || !prev || prev.from_me !== m.from_me || prev.sender_id !== m.sender_id;
        return (
          <div key={m.id || i}>
            {newDay && (
              <div className="my-3 flex justify-center">
                <span className="rounded-[6px] bg-surface px-3 py-1 text-xs text-ink-2 shadow-[0_1px_0.5px_rgba(0,0,0,0.1)]">
                  {dayLabel(m.ts)}
                </span>
              </div>
            )}
            <Bubble m={m} source={source} first={first} contact={contact} sender={group && first && !m.from_me ? senderName(m) : undefined} />
          </div>
        );
      })}
      </div>
    </div>
  );
}
