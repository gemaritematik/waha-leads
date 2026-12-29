import { Check } from "lucide-react";
import { AttachmentView } from "@/components/attachment";
import type { InboxMessage } from "@/lib/api";
import { cn } from "@/lib/utils";
import { MediaView, type MediaSource } from "./media";
import { clock } from "./time";

export function Bubble({ m, source, first, contact, sender }: { m: InboxMessage; source: MediaSource; first: boolean; /** Nama kontak, untuk kutipan. */ contact: string; /** Nama pengirim di atas pesan (grup). */ sender?: string }) {
  const mine = m.from_me;
  return (
    <div className={cn("flex px-[6%]", mine ? "justify-end" : "justify-start", first ? "mt-2.5" : "mt-0.5")}>
      <div
        className={cn(
          "relative max-w-[65%] rounded-[8px] px-2.5 pt-1.5 pb-1 shadow-[0_1px_0.5px_rgba(0,0,0,0.12)]",
          mine ? "bg-accent-soft" : "bg-surface",
          first && (mine ? "rounded-tr-none" : "rounded-tl-none"),
        )}
        data-from={mine ? "me" : "contact"}
      >
        {sender && (
          <div className="truncate text-sm font-medium text-accent" data-sender>
            {sender}
          </div>
        )}
        {m.quote && (
          <div
            data-quote
            title={m.quote.body || undefined}
            className={cn("mt-0.5 mb-1 min-w-0 rounded-[5px] border-l-[3px] bg-black/[0.045] px-2 py-1 text-sm", m.quote.from === "me" ? "border-accent" : "border-ink-3")}
          >
            {m.quote.from && (
              <div className={cn("truncate font-medium", m.quote.from === "me" ? "text-accent" : "text-ink-2")}>{m.quote.from === "me" ? "Kamu" : contact}</div>
            )}
            <div className="line-clamp-2 break-words text-ink-2">{m.quote.body || "Media"}</div>
          </div>
        )}
        {m.file && <AttachmentView file={m.file} />}
        {m.has_media && !m.file && <MediaView m={m} source={source} />}
        {m.body && (
          <span className="selectable text-[14px] leading-[19px] break-words whitespace-pre-wrap text-ink">{m.body}</span>
        )}
        <span className="float-right mt-1.5 ml-3 flex translate-y-0.5 items-center gap-0.5 text-[10.5px] text-ink-3">
          {clock(m.ts)}
          {mine && <Check className="size-3" aria-hidden />}
        </span>
      </div>
    </div>
  );
}
