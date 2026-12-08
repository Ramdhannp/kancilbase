import { useSyncExternalStore } from "react";
import { Mail, MailX } from "lucide-react";
import { Button } from "@/components/ui/button";
import { clearMailbox, MAILBOX_EVENT, readMailbox, resetMailThrottle, setSignupOpen, setSmtpConfigured, signupOpen, smtpConfigured } from "@/lib/accountAuth";

function subscribe(cb: () => void) {
  window.addEventListener(MAILBOX_EVENT, cb);
  return () => window.removeEventListener(MAILBOX_EVENT, cb);
}

// useSyncExternalStore butuh nilai yang stabil antar panggilan: bandingkan lewat string.
const snapshot = () => JSON.stringify({ mails: readMailbox(), smtp: smtpConfigured(), signup: signupOpen() });

/**
 * Hanya mode dev dengan data tiruan: kotak surat pengganti SMTP. Menampilkan email yang "terkirim"
 * beserta tautannya, dan tombol untuk mematikan SMTP agar kondisi "email belum diatur" bisa dicoba.
 */
export function DevMailbox() {
  const state = JSON.parse(useSyncExternalStore(subscribe, snapshot)) as { mails: ReturnType<typeof readMailbox>; smtp: boolean; signup: boolean };
  return (
    <section aria-label="Kotak surat demo" className="space-y-2 rounded-md border border-dashed border-border px-3 py-2.5 text-left text-xs">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="flex items-center gap-1.5 font-medium text-fg">
          <Mail className="size-3.5" aria-hidden="true" />
          Kotak surat demo
        </p>
        <div className="flex items-center gap-1">
          <button type="button" onClick={() => setSmtpConfigured(!state.smtp)} className="underline underline-offset-2 hover:text-fg">
            {state.smtp ? "matikan SMTP" : "nyalakan SMTP"}
          </button>
          <span aria-hidden="true">·</span>
          <button type="button" onClick={() => setSignupOpen(!state.signup)} className="underline underline-offset-2 hover:text-fg">
            {state.signup ? "tutup pendaftaran" : "buka pendaftaran"}
          </button>
          <span aria-hidden="true">·</span>
          <button type="button" onClick={resetMailThrottle} className="underline underline-offset-2 hover:text-fg">
            reset batas
          </button>
        </div>
      </div>
      {!state.smtp && (
        <p className="flex items-center gap-1.5 text-accent">
          <MailX className="size-3.5" aria-hidden="true" />
          SMTP mati (simulasi): email tidak terkirim.
        </p>
      )}
      {state.mails.length === 0 ? (
        <p>Belum ada email. Di server sungguhan email dikirim lewat SMTP; di sini muncul sebagai daftar.</p>
      ) : (
        <>
          <ul className="space-y-1.5">
            {state.mails.map((m) => (
              <li key={m.id} className="rounded-md bg-surface-muted px-2 py-1.5">
                <p className="font-medium text-fg">{m.subject}</p>
                <p>
                  Ke <span className="font-mono">{m.to}</span> ·{" "}
                  <a href={m.link} className="text-primary underline underline-offset-2">
                    buka tautan
                  </a>
                </p>
              </li>
            ))}
          </ul>
          <Button size="sm" variant="ghost" onClick={clearMailbox}>
            Kosongkan
          </Button>
        </>
      )}
    </section>
  );
}
