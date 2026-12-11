import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, BadgeCheck, ChevronLeft, ChevronRight, KeyRound, Loader2, LogOut, Mail, Menu, Monitor, Pencil, RefreshCw, Search, Smartphone, Trash2, UserX, Users, X } from "lucide-react";
import type { Collection, CollectionRecord } from "@/data/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { DeleteRecordsDialog } from "@/components/DeleteRecordsDialog";
import { RecordFormSheet, type RecordFormMode } from "@/components/RecordFormSheet";
import { describeDevice, relativeTime, revokeSessions } from "@/lib/adminAccess";
import { isApiError } from "@/lib/http";
import { andFilters, listRecords, searchFilter, updateRecord } from "@/lib/recordsApi";
import { listUserSessions, sendPasswordReset, sendVerification } from "@/lib/usersApi";
import { useQuery } from "@/lib/useApi";
import { cn } from "@/lib/utils";

const PER_PAGE = 25;
const selectClass = "h-8 rounded-md border border-border bg-surface px-2 text-[13px] text-fg focus-visible:outline-2 focus-visible:outline-offset-1 focus-visible:outline-primary";
const dateFmt = new Intl.DateTimeFormat("id-ID", { day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit" });

type VerifiedFilter = "all" | "yes" | "no";

function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

interface Props {
  collections: Collection[];
  onNotice: (message: string) => void;
  onOpenMenu: () => void;
}

export function UsersPage({ collections, onNotice, onOpenMenu }: Props) {
  const authCols = useMemo(() => collections.filter((c) => c.type === "auth"), [collections]);
  const [colName, setColName] = useState("users");
  const collection = authCols.find((c) => c.name === colName) ?? authCols[0];
  const [query, setQuery] = useState("");
  const [verified, setVerified] = useState<VerifiedFilter>("all");
  const [page, setPage] = useState(1);
  const [openId, setOpenId] = useState<string | null>(null);
  const dq = useDebounced(query.trim());

  const filter = collection ? andFilters(searchFilter(collection.fields, dq), verified === "yes" ? "verified = true" : verified === "no" ? "verified = false" : "") : "";
  const q = useQuery((signal) => listRecords(collection!.name, { page, perPage: PER_PAGE, sort: "-created_at", filter }, signal), [collection?.name, page, filter], { enabled: !!collection });
  const data = q.data;
  const rows = data?.items ?? [];
  const open = rows.find((r) => r.id === openId) ?? null;
  const hasName = !!collection?.fields.some((f) => f.name === "name");

  if (!collection) {
    return (
      <Shell onOpenMenu={onOpenMenu} right={null}>
        <p className="rounded-lg border border-dashed border-border bg-surface p-8 text-center text-[13px] text-fg-muted">Belum ada collection bertipe auth. Buat satu di halaman Collections untuk mengelola penggunanya di sini.</p>
      </Shell>
    );
  }

  const set = <T,>(setter: (v: T) => void) => (v: T) => {
    setter(v);
    setPage(1);
    setOpenId(null);
  };

  return (
    <Shell
      onOpenMenu={onOpenMenu}
      right={
        <>
          {authCols.length > 1 && (
            <select aria-label="Collection auth" value={collection.name} onChange={(e) => { setColName(e.target.value); setPage(1); setOpenId(null); }} className={selectClass}>
              {authCols.map((c) => (
                <option key={c.id} value={c.name}>
                  {c.name}
                </option>
              ))}
            </select>
          )}
          <Button size="md" onClick={q.reload} disabled={q.loading} aria-label="Muat ulang daftar pengguna">
            <RefreshCw className={cn(q.loading && "animate-spin")} aria-hidden="true" />
          </Button>
        </>
      }
    >
      <div className="flex min-h-0 flex-1">
        <div className="min-w-0 flex-1 overflow-auto p-4">
          <div className="mx-auto max-w-5xl space-y-3">
            <div role="search" className="flex flex-wrap items-center gap-2">
              <div className="relative min-w-56 flex-1">
                <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-fg-muted" aria-hidden="true" />
                <Input value={query} onChange={(e) => set(setQuery)(e.target.value)} placeholder="Cari email atau nama" aria-label="Cari pengguna" className="pl-8" />
              </div>
              <select aria-label="Status verifikasi" value={verified} onChange={(e) => set(setVerified)(e.target.value as VerifiedFilter)} className={selectClass}>
                <option value="all">Semua status</option>
                <option value="yes">Terverifikasi</option>
                <option value="no">Belum terverifikasi</option>
              </select>
              <p className="ml-auto text-xs text-fg-muted" aria-live="polite">
                <span className="font-mono text-fg">{data ? data.totalItems.toLocaleString("id-ID") : "…"}</span> pengguna
              </p>
            </div>

            {q.error && (
              <div className="flex flex-wrap items-center gap-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2.5 text-xs text-danger" role="alert">
                <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
                <span className="flex-1">Daftar pengguna tidak bisa dimuat: {q.error.message}</span>
                <Button size="sm" onClick={q.reload}>
                  <RefreshCw aria-hidden="true" />
                  Coba lagi
                </Button>
              </div>
            )}

            {!data && q.loading ? (
              <p className="flex items-center gap-2 py-6 text-xs text-fg-muted" role="status">
                <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
                Memuat pengguna…
              </p>
            ) : data && rows.length === 0 ? (
              <div className="rounded-lg border border-dashed border-border bg-surface p-8 text-center">
                <Users className="mx-auto size-8 text-fg-muted" aria-hidden="true" />
                <p className="mt-2 text-sm font-medium">{dq || verified !== "all" ? "Tidak ada pengguna yang cocok" : "Belum ada pengguna"}</p>
                <p className="mt-1 text-[13px] text-fg-muted">{dq || verified !== "all" ? "Ubah kata kunci atau saringan." : `Pengguna muncul di sini setelah mendaftar lewat /api/collections/${collection.name}/records atau dibuat dari halaman Collections.`}</p>
              </div>
            ) : data ? (
              <div className={cn("overflow-x-auto rounded-lg border border-border bg-surface", q.loading && "opacity-60")}>
                <table className="w-full min-w-[32rem] text-left text-[13px]">
                  <caption className="sr-only">Daftar pengguna {collection.name}</caption>
                  <thead className="border-b border-border bg-surface-muted text-xs text-fg-muted">
                    <tr>
                      <th scope="col" className="px-3 py-2 font-medium">Email</th>
                      {hasName && <th scope="col" className="px-3 py-2 font-medium">Nama</th>}
                      <th scope="col" className="px-3 py-2 font-medium">Status</th>
                      <th scope="col" className="px-3 py-2 font-medium">Dibuat</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-border">
                    {rows.map((r) => (
                      <tr key={r.id} className={cn("hover:bg-surface-muted", openId === r.id && "bg-primary-soft/40")}>
                        <td className="px-3 py-2">
                          <button type="button" onClick={() => setOpenId(openId === r.id ? null : r.id)} aria-expanded={openId === r.id} className="max-w-64 truncate text-left font-medium hover:text-primary">
                            {String(r.email ?? r.id)}
                          </button>
                        </td>
                        {hasName && <td className="px-3 py-2">{r.name ? String(r.name) : <span className="text-fg-muted">—</span>}</td>}
                        <td className="px-3 py-2">
                          {r.verified ? (
                            <Badge tone="primary">
                              <BadgeCheck className="size-3" aria-hidden="true" />
                              Terverifikasi
                            </Badge>
                          ) : (
                            <Badge tone="neutral">Belum diverifikasi</Badge>
                          )}
                        </td>
                        <td className="px-3 py-2 text-xs whitespace-nowrap text-fg-muted">{typeof r.created_at === "string" ? dateFmt.format(new Date(r.created_at)) : "—"}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            ) : null}

            {data && data.totalPages > 1 && (
              <nav aria-label="Halaman daftar pengguna" className="flex items-center justify-between gap-2 text-[13px]">
                <p className="text-xs text-fg-muted">
                  <span className="font-mono text-fg">
                    {(data.page - 1) * data.perPage + 1}–{Math.min(data.page * data.perPage, data.totalItems)}
                  </span>{" "}
                  dari {data.totalItems.toLocaleString("id-ID")}
                </p>
                <div className="flex items-center gap-1">
                  <Button size="sm" disabled={data.page <= 1 || q.loading} onClick={() => { setPage(data.page - 1); setOpenId(null); }} aria-label="Halaman sebelumnya">
                    <ChevronLeft /> Sebelumnya
                  </Button>
                  <span className="px-2 text-xs text-fg-muted">
                    {data.page} / {data.totalPages}
                  </span>
                  <Button size="sm" disabled={data.page >= data.totalPages || q.loading} onClick={() => { setPage(data.page + 1); setOpenId(null); }} aria-label="Halaman berikutnya">
                    Berikutnya <ChevronRight />
                  </Button>
                </div>
              </nav>
            )}
          </div>
        </div>

        {open && (
          <UserDetail
            key={open.id}
            collection={collection}
            user={open}
            onClose={() => setOpenId(null)}
            onChanged={() => q.reload()}
            onDeleted={() => {
              setOpenId(null);
              q.reload();
            }}
            onNotice={onNotice}
          />
        )}
      </div>
    </Shell>
  );
}

function Shell({ children, right, onOpenMenu }: { children: React.ReactNode; right: React.ReactNode; onOpenMenu: () => void }) {
  return (
    <main className="flex min-w-0 flex-1 flex-col">
      <header className="flex flex-wrap items-center gap-2 border-b border-border bg-surface px-4 py-3">
        <button type="button" onClick={onOpenMenu} className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg lg:hidden" aria-label="Buka menu">
          <Menu className="size-5" />
        </button>
        <Users className="size-5 text-fg-muted" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <h1 className="text-xl font-semibold">Users</h1>
          <p className="text-xs text-fg-muted">Kelola akun pengguna aplikasimu: ubah, hapus, kirim email, dan keluarkan sesi.</p>
        </div>
        {right}
      </header>
      {children}
    </main>
  );
}

function mailError(e: unknown): string {
  if (isApiError(e)) {
    if (e.status === 503) return "SMTP belum diatur, jadi email tidak bisa dikirim. Atur di Settings → Email.";
    if (e.status === 429) return e.retryAfter ? `Terlalu banyak permintaan. Coba lagi dalam ${e.retryAfter} detik.` : "Terlalu banyak permintaan. Coba lagi sebentar.";
    return e.message;
  }
  return e instanceof Error ? e.message : "Email tidak bisa dikirim.";
}

function UserDetail({ collection, user, onClose, onChanged, onDeleted, onNotice }: { collection: Collection; user: CollectionRecord; onClose: () => void; onChanged: () => void; onDeleted: () => void; onNotice: (m: string) => void }) {
  const email = String(user.email ?? "");
  const [form, setForm] = useState<RecordFormMode | null>(null);
  const [deleting, setDeleting] = useState<CollectionRecord[] | null>(null);
  const [busy, setBusy] = useState<"verify" | "reset" | null>(null);
  const [failure, setFailure] = useState("");
  const sessionsQ = useQuery((signal) => listUserSessions(collection.name, user.id, signal), [collection.name, user.id]);
  const sessions = sessionsQ.data ?? [];
  const [revoking, setRevoking] = useState(false);

  async function mail(kind: "verify" | "reset") {
    if (busy) return;
    setBusy(kind);
    setFailure("");
    try {
      if (kind === "verify") await sendVerification(collection.name, email);
      else await sendPasswordReset(collection.name, email);
      onNotice(kind === "verify" ? `Email verifikasi dikirim ke ${email}.` : `Tautan reset password dikirim ke ${email}.`);
    } catch (e) {
      setFailure(mailError(e));
    } finally {
      setBusy(null);
    }
  }

  async function revoke(ids: string[]) {
    if (revoking || ids.length === 0) return;
    setRevoking(true);
    setFailure("");
    try {
      const n = await revokeSessions(ids);
      onNotice(n === 1 ? "1 sesi dikeluarkan." : `${n} sesi dikeluarkan.`);
    } catch (e) {
      setFailure(e instanceof Error ? e.message : "Sesi tidak bisa dikeluarkan.");
    } finally {
      setRevoking(false);
      sessionsQ.reload();
    }
  }

  const fields = collection.fields.filter((f) => !f.hidden && f.name !== "id" && f.name !== "email" && f.name !== "verified" && f.name !== "created_at" && f.name !== "updated_at");

  return (
    <aside aria-label={`Detail ${email}`} className="w-96 shrink-0 overflow-auto border-l border-border bg-surface p-4 max-lg:fixed max-lg:inset-y-0 max-lg:right-0 max-lg:z-30 max-lg:w-full max-lg:max-w-md max-lg:shadow-xl">
      <div className="flex items-start gap-2">
        <h2 className="min-w-0 flex-1 text-sm font-semibold break-all">{email}</h2>
        <Button variant="ghost" size="icon" onClick={onClose} aria-label="Tutup detail">
          <X />
        </Button>
      </div>
      <div className="mt-2 flex flex-wrap items-center gap-2">
        {user.verified ? (
          <Badge tone="primary">
            <BadgeCheck className="size-3" aria-hidden="true" />
            Terverifikasi
          </Badge>
        ) : (
          <Badge tone="neutral">Belum diverifikasi</Badge>
        )}
        <span className="font-mono text-[11px] text-fg-muted">{user.id}</span>
      </div>

      <div className="mt-4 flex flex-wrap gap-2">
        <Button onClick={() => setForm({ kind: "edit", record: user })}>
          <Pencil aria-hidden="true" />
          Ubah
        </Button>
        {!user.verified && (
          <Button onClick={() => void mail("verify")} disabled={busy !== null}>
            {busy === "verify" ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Mail aria-hidden="true" />}
            Kirim ulang verifikasi
          </Button>
        )}
        <Button onClick={() => void mail("reset")} disabled={busy !== null}>
          {busy === "reset" ? <Loader2 className="animate-spin" aria-hidden="true" /> : <KeyRound aria-hidden="true" />}
          Kirim reset password
        </Button>
        <Button variant="danger" onClick={() => setDeleting([user])}>
          <Trash2 aria-hidden="true" />
          Hapus
        </Button>
      </div>
      {failure && (
        <p className="mt-3 rounded-md border border-danger/30 bg-danger-soft px-3 py-2 text-xs text-danger" role="alert">
          {failure}
        </p>
      )}

      <dl className="mt-4 space-y-3 border-t border-border pt-4 text-[13px]">
        {fields.map((f) => (
          <div key={f.name}>
            <dt className="text-xs text-fg-muted">{f.name}</dt>
            <dd className="break-words">{user[f.name] === null || user[f.name] === undefined || user[f.name] === "" ? <span className="text-fg-muted">—</span> : typeof user[f.name] === "object" ? <code className="font-mono text-xs">{JSON.stringify(user[f.name])}</code> : String(user[f.name])}</dd>
          </div>
        ))}
        <div>
          <dt className="text-xs text-fg-muted">Dibuat</dt>
          <dd>{typeof user.created_at === "string" ? dateFmt.format(new Date(user.created_at)) : "—"}</dd>
        </div>
        <div>
          <dt className="text-xs text-fg-muted">Diubah</dt>
          <dd>{typeof user.updated_at === "string" ? dateFmt.format(new Date(user.updated_at)) : "—"}</dd>
        </div>
      </dl>

      <section aria-labelledby="user-sessions" className="mt-4 space-y-2 border-t border-border pt-4">
        <h3 id="user-sessions" className="flex items-center gap-2 text-[13px] font-semibold">
          Sesi aktif
          {sessionsQ.data && <span className="font-mono text-xs font-normal text-fg-muted">{sessions.length}</span>}
        </h3>
        {sessionsQ.error && !sessionsQ.data ? (
          <p className="text-xs text-danger" role="alert">
            Sesi tidak bisa dimuat: {sessionsQ.error.message}{" "}
            <button type="button" onClick={sessionsQ.reload} className="underline">
              Coba lagi
            </button>
          </p>
        ) : !sessionsQ.data ? (
          <p className="flex items-center gap-2 text-xs text-fg-muted" role="status">
            <Loader2 className="size-3.5 animate-spin" aria-hidden="true" />
            Memuat sesi…
          </p>
        ) : sessions.length === 0 ? (
          <p className="text-xs text-fg-muted">Tidak ada sesi aktif.</p>
        ) : (
          <>
            <ul className="space-y-1.5">
              {sessions.map((s) => {
                const device = describeDevice(s.userAgent);
                const Icon = /iOS|Android/.test(device) ? Smartphone : Monitor;
                return (
                  <li key={s.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-border px-3 py-2">
                    <Icon className="size-4 shrink-0 text-fg-muted" aria-hidden="true" />
                    <div className="min-w-0 flex-1 basis-32">
                      <p className="text-[13px] font-medium">{device}</p>
                      <p className="text-xs text-fg-muted">
                        <span className="font-mono">{s.ip || "—"}</span> · aktif {relativeTime(s.lastActiveAt)}
                      </p>
                    </div>
                    <Button size="sm" onClick={() => void revoke([s.id])} disabled={revoking} aria-label={`Keluarkan sesi ${device} milik ${email}`}>
                      <LogOut aria-hidden="true" />
                      Keluarkan
                    </Button>
                  </li>
                );
              })}
            </ul>
            {sessions.length > 1 && (
              <Button size="sm" variant="outline" onClick={() => void revoke(sessions.map((s) => s.id))} disabled={revoking}>
                <UserX aria-hidden="true" />
                Keluarkan semua sesi
              </Button>
            )}
          </>
        )}
      </section>

      <RecordFormSheet
        mode={form}
        collection={collection}
        onClose={() => setForm(null)}
        onSubmit={async (values, before) => {
          if (!before) return;
          await updateRecord(collection.name, before.id, values);
          onNotice("Pengguna disimpan.");
          setForm(null);
          onChanged();
        }}
        onDelete={(record) => setDeleting([record])}
      />
      <DeleteRecordsDialog
        records={deleting}
        collection={collection}
        onClose={() => setDeleting(null)}
        onDone={(deleted) => {
          setDeleting(null);
          if (deleted.length > 0) {
            onNotice("Pengguna dihapus.");
            setForm(null);
            onDeleted();
          }
        }}
      />
    </aside>
  );
}
