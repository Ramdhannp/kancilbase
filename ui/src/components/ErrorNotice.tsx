import type { ReactNode } from "react";
import { AlertTriangle } from "lucide-react";
import { CopyButton } from "@/components/CopyButton";
import { friendlyError, safeMessage } from "@/lib/errors";
import { cn } from "@/lib/utils";

const TONE = {
  danger: "border-danger/30 bg-danger-soft text-danger",
  accent: "border-accent/30 bg-accent-soft text-accent",
  info: "border-info/30 bg-info-soft text-info",
};

interface ErrorNoticeProps {
  status: number;
  /** Pesan dari server; disaring dulu agar detail internal tidak tampil. */
  message?: string;
  /** Error per field dari body `data`. */
  fields?: Record<string, unknown>;
  requestId?: string;
  className?: string;
  /** Aksi pemulihan (mis. tombol kirim ulang), tampil di bawah saran. */
  children?: ReactNode;
}

/** Kotak error seragam: judul ramah + saran, pesan server yang aman, dan request id untuk dilaporkan. */
export function ErrorNotice({ status, message, fields, requestId, className, children }: ErrorNoticeProps) {
  const f = friendlyError(status);
  const detail = safeMessage(status, message);
  const fieldEntries = Object.entries(fields ?? {}).filter(([k]) => k !== "requestId");
  return (
    <div role="alert" className={cn("flex gap-2 rounded-md border px-3 py-2 text-xs", TONE[f.tone], className)}>
      <AlertTriangle className="mt-px size-3.5 shrink-0" aria-hidden="true" />
      <div className="min-w-0 flex-1 space-y-1">
        <p className="font-semibold">
          {f.title}
          {status > 0 && <span className="ml-1.5 font-mono font-normal opacity-75">{status}</span>}
        </p>
        {detail !== f.title + "." && <p>{detail}</p>}
        {fieldEntries.length > 0 && (
          <ul className="list-inside list-disc">
            {fieldEntries.map(([k, v]) => (
              <li key={k}>
                <span className="font-mono">{k}</span>: {typeof v === "object" && v && "message" in v ? String((v as { message: unknown }).message) : String(v)}
              </li>
            ))}
          </ul>
        )}
        <p className="opacity-80">{f.hint}</p>
        {children && <div className="flex flex-wrap gap-2 pt-1">{children}</div>}
        {requestId && (
          <p className="flex items-center gap-1.5 opacity-80">
            Request id <span className="font-mono">{requestId}</span>
            <CopyButton text={requestId} label="Salin id" className="h-6 px-1.5 text-[11px]" />
          </p>
        )}
      </div>
    </div>
  );
}
