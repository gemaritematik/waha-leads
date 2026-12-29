import { Check, Copy } from "lucide-react";
import { useState } from "react";
import { Button } from "@/components/ui/button";

export function CopyButton({ text, label }: { text: string; label: string }) {
  const [done, setDone] = useState(false);
  return (
    <Button
      size="sm"
      onClick={async () => {
        await navigator.clipboard.writeText(text);
        setDone(true);
        setTimeout(() => setDone(false), 1500);
      }}
    >
      {done ? <Check /> : <Copy />}
      {done ? "Tersalin" : label}
    </Button>
  );
}

export function CopyField({ label, value, shown, copyLabel }: { label: string; value: string; shown: string; copyLabel: string }) {
  return (
    <div>
      <div className="mb-1 text-sm text-ink-3">{label}</div>
      <div className="flex items-center gap-2">
        <code className="min-w-0 flex-1 truncate rounded-[5px] border border-line bg-paper px-2 py-1.5 font-mono text-sm">{shown}</code>
        <CopyButton text={value} label={copyLabel} />
      </div>
    </div>
  );
}
