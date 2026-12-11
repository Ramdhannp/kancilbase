import { ArrowRight, HardDrive, Lock, Menu, Network } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { EmailSettingsForm } from "@/components/settings/EmailSettingsForm";
import { LogSettingsForm } from "@/components/settings/LogSettingsForm";
import { OAuthSettingsForm } from "@/components/settings/OAuthSettingsForm";
import { LoadFailed, LoadingBlock, Panel } from "@/components/settings/shared";
import { fetchSchemaView, fetchStorageView } from "@/lib/settingsApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

export type SettingsTab = "app" | "email" | "oauth2" | "storage" | "schema" | "logs" | "network";

const TABS: { id: SettingsTab; label: string }[] = [
  { id: "app", label: "Aplikasi" },
  { id: "email", label: "Email" },
  { id: "oauth2", label: "OAuth2" },
  { id: "storage", label: "Storage" },
  { id: "schema", label: "Mode skema" },
  { id: "logs", label: "Log" },
  { id: "network", label: "Jaringan" },
];

/** `#/settings/<tab>` → tab; bawaan Aplikasi. */
export function settingsTabFromHash(hash: string): SettingsTab {
  const m = /^#\/settings\/([a-z0-9]+)/.exec(hash);
  return TABS.some((t) => t.id === m?.[1]) ? (m![1] as SettingsTab) : "app";
}

interface Props {
  tab: SettingsTab;
  onNotice: (message: string) => void;
  onOpenMenu: () => void;
}

export function SettingsPage({ tab, onNotice, onOpenMenu }: Props) {
  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Settings</h1>
          <p className="text-xs text-fg-muted">Pengaturan instance. Rahasia (kata sandi SMTP, kunci S3) hanya dari environment server.</p>
        </div>
      </header>
      <nav aria-label="Bagian Settings" className="flex gap-1 overflow-x-auto border-b border-border bg-surface px-4">
        {TABS.map((t) => (
          <a
            key={t.id}
            href={`#/settings/${t.id}`}
            aria-current={tab === t.id ? "page" : undefined}
            className={cn("border-b-2 px-3 py-2 text-[13px] font-medium whitespace-nowrap", tab === t.id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg")}
          >
            {t.label}
          </a>
        ))}
      </nav>
      <div className="min-h-0 flex-1 overflow-y-auto">
        <div className="mx-auto max-w-3xl space-y-4 px-4 py-6">
          {tab === "app" && <EmailSettingsForm section="app" onNotice={onNotice} />}
          {tab === "email" && <EmailSettingsForm section="email" onNotice={onNotice} />}
          {tab === "oauth2" && <OAuthSettingsForm onNotice={onNotice} />}
          {tab === "storage" && <StorageSummary />}
          {tab === "schema" && <SchemaSummary />}
          {tab === "logs" && <LogSettingsForm onNotice={onNotice} />}
          {tab === "network" && <NetworkInfo />}
        </div>
      </div>
    </main>
  );
}

function Row({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex justify-between gap-3">
      <dt className="text-fg-muted">{label}</dt>
      <dd className="text-right">{children}</dd>
    </div>
  );
}

function Go({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <a href={href} className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline">
      {children}
      <ArrowRight className="size-3" aria-hidden="true" />
    </a>
  );
}

function StorageSummary() {
  const q = useQuery((signal) => fetchStorageView(signal), []);
  const s = q.data;
  return (
    <Panel id="set-storage" title="Storage berkas" description="Driver dan batas ukuran diatur di halaman Berkas & Media.">
      {!s ? (
        q.error ? <LoadFailed what="Pengaturan storage" error={q.error} onRetry={q.reload} /> : <LoadingBlock label="Memuat pengaturan storage…" />
      ) : (
        <>
          <dl className="space-y-2 text-[13px]">
            <Row label="Driver unggahan baru">
              <Badge tone="primary">{s.driver}</Badge>
            </Row>
            <Row label="Driver tersedia">{s.available.join(", ") || "—"}</Row>
            <Row label="Batas ukuran efektif">{s.effectiveMB} MB</Row>
            <Row label="Kredensial S3">{s.s3.credentialsConfigured ? "terbaca dari environment" : "belum diatur"}</Row>
          </dl>
          {s.warnings.length > 0 && (
            <ul className="space-y-1 text-xs text-accent">
              {s.warnings.map((w, i) => (
                <li key={`${w.code}-${i}`}>{w.message}</li>
              ))}
            </ul>
          )}
        </>
      )}
      <Go href="#/files/penyimpanan">
        <HardDrive className="size-3" aria-hidden="true" />
        Buka pengaturan penyimpanan
      </Go>
    </Panel>
  );
}

function SchemaSummary() {
  const q = useQuery((signal) => fetchSchemaView(signal), []);
  const s = q.data;
  return (
    <Panel id="set-schema" title="Mode skema" description="Mode lingkungan dan kunci perubahan skema. Membuka kunci di production dilakukan dari halaman Migrasi (dengan alasan dan konfirmasi).">
      {!s ? (
        q.error ? <LoadFailed what="Pengaturan skema" error={q.error} onRetry={q.reload} /> : <LoadingBlock label="Memuat pengaturan skema…" />
      ) : (
        <dl className="space-y-2 text-[13px]">
          <Row label="Mode">
            <Badge tone={s.env === "production" ? "accent" : "info"}>{s.env}</Badge>
          </Row>
          <Row label="Perubahan skema dari admin UI">
            <span className="inline-flex items-center gap-1.5">
              <Lock className="size-3.5" aria-hidden="true" />
              {s.allowSchemaChanges ? "diizinkan" : "dikunci"}
            </span>
          </Row>
          <Row label="Menulis file migrasi">{s.writeMigrationFiles ? "ya" : "tidak"}</Row>
          <Row label="Folder migrasi">
            <span className="font-mono text-xs">{s.migrationsDir}</span>
          </Row>
        </dl>
      )}
      <Go href="#/migrations/settings">Buka pengaturan mode di Migrasi</Go>
    </Panel>
  );
}

function NetworkInfo() {
  return (
    <Panel id="set-network" title="Jaringan" description="CORS dan proxy tepercaya diatur saat server dijalankan, bukan dari admin UI, karena salah atur bisa mengunci semua klien.">
      <dl className="space-y-3 text-[13px]">
        <div>
          <dt className="flex items-center gap-1.5 font-medium">
            <Network className="size-3.5 text-fg-muted" aria-hidden="true" />
            Origin CORS
          </dt>
          <dd className="mt-1 text-xs text-fg-muted">
            Isi <code className="font-mono text-fg">KANCIL_CORS_ORIGINS</code> (atau <code className="font-mono text-fg">--cors-origins</code>) dengan origin yang boleh memanggil API dari peramban, dipisah koma, atau <code className="font-mono text-fg">*</code>. Kosong = tanpa header CORS. <code className="font-mono">/api/admin</code> dan <code className="font-mono">/_/</code> tidak pernah mendapat CORS.
          </dd>
        </div>
        <div>
          <dt className="flex items-center gap-1.5 font-medium">
            <Network className="size-3.5 text-fg-muted" aria-hidden="true" />
            Proxy tepercaya
          </dt>
          <dd className="mt-1 text-xs text-fg-muted">
            Isi <code className="font-mono text-fg">KANCIL_TRUSTED_PROXIES</code> (atau <code className="font-mono text-fg">--trusted-proxies</code>) dengan CIDR proxy/load balancer, mis. <code className="font-mono text-fg">10.0.0.0/8</code>. Dari alamat itu <code className="font-mono">X-Forwarded-For</code> dan <code className="font-mono">X-Forwarded-Proto</code> dipercaya; tanpa ini semua klien tampak berasal dari satu IP (batas laju dan log menjadi keliru).
          </dd>
        </div>
      </dl>
      <p className="text-xs text-fg-muted">Nilai yang sedang berlaku tidak dikirim ke admin UI. Mulai ulang server setelah mengubahnya.</p>
    </Panel>
  );
}
