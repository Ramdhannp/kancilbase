import { useEffect, useRef, useState } from "react";
import { AlertTriangle, CheckCircle2, Lock, LockOpen, Menu, Pencil, Plus, Trash2 } from "lucide-react";
import { migrations as initialMigrations, type Migration } from "@/data/migrations";
import type { Collection, RuleLogEntry } from "@/data/types";
import { AppSidebar, type Page } from "@/components/AppSidebar";
import { ApiExplorer } from "@/components/ApiExplorer";
import { FilesPage, filesViewFromHash } from "@/components/FilesPage";
import { RulesPage, rulesViewFromHash } from "@/components/RulesPage";
import { PublicBadge } from "@/components/PublicMarker";
import { MigrationsPage } from "@/components/MigrationsPage";
import { HooksPage, type HooksView } from "@/components/HooksPage";
import { RealtimePage } from "@/components/RealtimePage";
import { PluginsPage, type PluginsView } from "@/components/PluginsPage";
import { otpLogs, paymentLogs } from "@/data/pluginLogs";
import { initialPlugins, type Plugin } from "@/data/plugins";
import { missingSettings } from "@/lib/plugins";
import { applyPatch } from "@/lib/pluginConfig";
import { QuickstartPage } from "@/components/QuickstartPage";
import { OverviewPage } from "@/components/OverviewPage";
import { LoginPage } from "@/components/LoginPage";
import { SetupPage } from "@/components/SetupPage";
import { ForgotPasswordPage } from "@/components/ForgotPasswordPage";
import { ResetPasswordPage } from "@/components/ResetPasswordPage";
import { RegisterPage } from "@/components/RegisterPage";
import { VerifyEmailPage } from "@/components/VerifyEmailPage";
import { authRouteFromHash, type AuthRoute } from "@/lib/accountAuth";
import { isPublicHash, peekReturnTo, rememberReturnTo, returnLabel, takeReturnTo } from "@/lib/sessionRoute";
import { logout, REFRESH_AHEAD_MS, SESSION_END_MESSAGE, toAuthError, type AdminSession, type OAuthError } from "@/lib/auth";
import { resetBoot, startBoot, type BootState } from "@/lib/boot";
import { BootScreen } from "@/components/BootScreen";
import { onNotSuperuser, refreshAccessToken, restoreSession } from "@/lib/http";
import { clearSession, getSession, onLogout, readPersisted, REFRESH_KEY, subscribeSession, watchOtherTabs } from "@/lib/sessionStore";
import { MigrationBanner } from "@/components/MigrationBanner";
import { migrationWarnings } from "@/lib/migrationWarnings";
import { AdminAccessPage } from "@/components/AdminAccessPage";
import { SessionMenu, type RefreshState } from "@/components/SessionMenu";
import { AdminLayout } from "@/components/AdminLayout";
import type { HookFile, HooksRuntime } from "@/data/hooks";
import { fetchExecutions, fetchHooks, reloadHooks, runCronNow } from "@/lib/hooksApi";
import { ApiError } from "@/lib/http";
import { useQuery } from "@/lib/useApi";
import { CollectionList } from "@/components/CollectionList";
import { CollectionTypeIcon } from "@/components/CollectionTypeIcon";
import { DeleteCollectionDialog } from "@/components/DeleteCollectionDialog";
import { CollectionFormDialog, type CollectionFormMode, type CollectionFormResult } from "@/components/CollectionFormDialog";
import { RecordsTable } from "@/components/RecordsTable";
import { FieldsView } from "@/components/FieldsView";
import { RulesEditor } from "@/components/RulesEditor";
import { ApiPreview } from "@/components/ApiPreview";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { lockStatus, publicAccess } from "@/lib/lock";
import { loadSchemaSettings, schemaEditable, SCHEMA_LOCKED_REASON, type SchemaSettings } from "@/lib/schemaMode";
import { fetchSchemaSettings, listCollections, withMigration } from "@/lib/schemaApi";
import { fetchRuleHistory, saveRules } from "@/lib/rulesApi";
import { schemaErrorMessage } from "@/lib/schemaApi";
import { cn } from "@/lib/utils";

type Tab = "records" | "fields" | "rules" | "api";

const tabs: { id: Tab; label: string }[] = [
  { id: "records", label: "Records" },
  { id: "fields", label: "Fields" },
  { id: "rules", label: "Rules" },
  { id: "api", label: "API Preview" },
];

const typeLabel = { base: "base", auth: "auth", view: "view" } as const;

type MigrationsView = "files" | "settings" | "snapshot" | "audit";

function viewFromHash(): MigrationsView {
  const h = window.location.hash;
  if (h.startsWith("#/migrations/settings")) return "settings";
  if (h.startsWith("#/migrations/snapshot")) return "snapshot";
  if (h.startsWith("#/migrations/audit")) return "audit";
  return "files";
}

function hooksViewFromHash(): HooksView {
  const h = window.location.hash;
  if (h.startsWith("#/hooks/records")) return "records";
  if (h.startsWith("#/hooks/routes")) return "routes";
  if (h.startsWith("#/hooks/cron")) return "cron";
  if (h.startsWith("#/hooks/logs")) return "logs";
  return "files";
}

/** `#/collections/<nama>/<tab>` → collection & tab yang dibuka (tautan dari halaman lain). */
function collectionLinkFromHash(): { name?: string; tab?: Tab } {
  const m = /^#\/collections\/([^/?]+)(?:\/(records|fields|rules|api))?/.exec(window.location.hash);
  if (!m) return {};
  try {
    return { name: decodeURIComponent(m[1]), tab: m[2] as Tab | undefined };
  } catch {
    return {};
  }
}

function pluginsViewFromHash(): PluginsView {
  return window.location.hash.startsWith("#/plugins/logs") ? "logs" : "plugins";
}

function pageFromHash(): Page {
  const h = window.location.hash;
  if (h.startsWith("#/api-explorer")) return "api-explorer";
  if (h.startsWith("#/rules")) return "rules";
  if (h.startsWith("#/migrations")) return "migrations";
  if (h.startsWith("#/hooks")) return "hooks";
  if (h.startsWith("#/realtime")) return "realtime";
  if (h.startsWith("#/plugins")) return "plugins";
  if (h.startsWith("#/files")) return "files";
  if (h.startsWith("#/quickstart")) return "quickstart";
  if (h.startsWith("#/admins")) return "admins";
  if (h.startsWith("#/collections")) return "collections";
  // Hash kosong / tak dikenal → halaman utama panel (Beranda).
  return "overview";
}

export default function App() {
  const [collections, setCollections] = useState<Collection[]>([]);
  const [collectionsState, setCollectionsState] = useState<{ status: "loading" } | { status: "ready" } | { status: "error"; message: string }>({ status: "loading" });
  const [filesView, setFilesView] = useState(() => filesViewFromHash(window.location.hash));
  const [ruleLogs, setRuleLogs] = useState<RuleLogEntry[]>([]);
  const [selectedId, setSelectedId] = useState("");
  const [tab, setTab] = useState<Tab>(() => collectionLinkFromHash().tab ?? "records");
  const [menuOpen, setMenuOpen] = useState(false);
  const [formMode, setFormMode] = useState<CollectionFormMode | null>(null);
  const [deleting, setDeleting] = useState<Collection | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [boot, setBoot] = useState<BootState>({ status: "loading" });
  const [bootKey, setBootKey] = useState(0);
  const [session, setSession] = useState<AdminSession | null>(getSession);
  const [setupNeeded, setSetupNeeded] = useState(false);
  const [setupTokenRequired, setSetupTokenRequired] = useState(false);
  const [loginReason, setLoginReason] = useState<string | undefined>(undefined);
  const [oauthError, setOauthError] = useState<OAuthError | null>(null);
  const [forbidden, setForbidden] = useState(false);
  const [refreshState, setRefreshState] = useState<RefreshState>("idle");
  // Halaman akun publik (lupa/reset password, verifikasi email): tampil dengan atau tanpa sesi.
  const [authRoute, setAuthRoute] = useState<AuthRoute | null>(() => authRouteFromHash(window.location.hash));

  // Sesi berubah (login, refresh, logout) → state React; logout global membawa alasan untuk halaman login.
  useEffect(() => {
    const offs = [
      subscribeSession((s) => {
        setSession(s);
        if (!s) setRefreshState("idle");
        else setForbidden(false);
      }),
      onLogout((reason) => setLoginReason(SESSION_END_MESSAGE[reason])),
      onNotSuperuser(() => setForbidden(true)),
      watchOtherTabs(),
    ];
    // Masuk dari tab lain (refresh token baru muncul di storage) → pulihkan sesi di tab ini.
    const onStorage = (e: StorageEvent) => {
      if ((e.key === REFRESH_KEY || e.key === null) && !getSession() && readPersisted()) {
        restoreSession().then((ok) => ok && setLoginReason(undefined)).catch(() => {});
      }
    };
    window.addEventListener("storage", onStorage);
    return () => {
      offs.forEach((off) => off());
      window.removeEventListener("storage", onStorage);
    };
  }, []);

  // Saat dibuka: kode OAuth2 dari URL → tukar; refresh token tersimpan → pulihkan; selain itu cek status setup.
  useEffect(() => {
    let alive = true;
    startBoot().then(
      (r) => {
        if (!alive) return;
        setSession(r.session);
        setSetupNeeded(r.setupNeeded);
        setSetupTokenRequired(r.setupTokenRequired);
        if (r.oauthError) setOauthError(r.oauthError);
        setBoot({ status: "ready" });
      },
      (e: unknown) => {
        if (alive) setBoot({ status: "error", error: toAuthError(e) });
      },
    );
    return () => {
      alive = false;
    };
  }, [bootKey]);

  const sessionRef = useRef(session);
  sessionRef.current = session;

  // Tujuan sebelum login diingat; tanpa sesi, setiap pindah ke halaman admin memperbaruinya.
  const [returnHash, setReturnHash] = useState<string | null>(peekReturnTo);
  const trackReturn = () => {
    rememberReturnTo(window.location.hash);
    setReturnHash(peekReturnTo());
  };
  useEffect(() => {
    if (!session) trackReturn();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session]);

  // Sudah masuk tetapi membuka #/login: langsung ke Beranda.
  useEffect(() => {
    if (session && window.location.hash === "#/login") window.location.replace("#/");
  }, [session]);

  async function renewSession() {
    setRefreshState("refreshing");
    try {
      await refreshAccessToken();
      setRefreshState("idle");
    } catch {
      setRefreshState("error"); // jaringan/5xx: sesi dipertahankan, coba lagi
      window.setTimeout(() => renewRef.current(), 15_000);
    }
  }
  const renewRef = useRef(renewSession);
  renewRef.current = renewSession;

  // Perpanjang token akses otomatis sebelum habis; refresh ditolak → event logout → halaman login dengan alasan.
  const accessExpiresAt = session?.expiresAt;
  useEffect(() => {
    if (!accessExpiresAt) return;
    const wait = Math.max(0, new Date(accessExpiresAt).getTime() - Date.now() - REFRESH_AHEAD_MS);
    const t = window.setTimeout(() => renewRef.current(), wait);
    return () => window.clearTimeout(t);
  }, [accessExpiresAt]);

  const sessionId = session?.record.id;
  // Mode lingkungan (dev/production) dan kunci skema dari server.
  useEffect(() => {
    if (!sessionId) return;
    const ctrl = new AbortController();
    fetchSchemaSettings(ctrl.signal)
      .then((r) =>
        setSchemaSettings((cur) => ({
          ...cur,
          env: r.env,
          allowSchemaChangesInProduction: r.allowSchemaChangesInProduction,
          writeMigrationFiles: r.writeMigrationFiles,
          migrationsDir: r.migrationsDir,
        })),
      )
      .catch(() => {});
    return () => ctrl.abort();
  }, [sessionId]);
  const [page, setPage] = useState<Page>(pageFromHash);
  const [rulesView, setRulesView] = useState(() => rulesViewFromHash(window.location.hash));
  const collectionsRef = useRef(collections);
  collectionsRef.current = collections;
  const [migrationsView, setMigrationsView] = useState<MigrationsView>(viewFromHash);
  const [hooksView, setHooksView] = useState<HooksView>(hooksViewFromHash);
  const [pluginsView, setPluginsView] = useState<PluginsView>(pluginsViewFromHash);
  const [plugins, setPlugins] = useState<Plugin[]>(() => (new URLSearchParams(window.location.search).get("plugins") === "empty" ? [] : initialPlugins));
  const [migrationItems, setMigrationItems] = useState<Migration[]>(() => (new URLSearchParams(window.location.search).get("migrations") === "empty" ? [] : initialMigrations));
  // Keadaan metadata menurut file migrasi terakhir (pembanding snapshot).
  const [snapshotBaseline, setSnapshotBaseline] = useState<Collection[]>([]);
  const [schemaSettings, setSchemaSettings] = useState<SchemaSettings>(loadSchemaSettings);
  // JS Hooks: file & registrasi, riwayat muat ulang, dan log eksekusi dari server.
  const hooksQ = useQuery((signal) => fetchHooks(signal), [sessionId], { enabled: !!sessionId });
  const execQ = useQuery((signal) => fetchExecutions({}, signal), [sessionId], { enabled: !!sessionId });
  const hookFiles: HookFile[] = hooksQ.data?.files ?? [];
  const hookRuns = execQ.data ?? [];
  const hooksRuntime: HooksRuntime = { env: schemaSettings.env, hotReload: hooksQ.data?.runtime.hotReload ?? false, timeoutMs: hooksQ.data?.runtime.timeoutMs ?? 5000, esbuild: hooksQ.data?.runtime.esbuild ?? "" };
  const canEditSchema = schemaEditable(schemaSettings);

  useEffect(() => {
    const onHash = () => {
      if (!sessionRef.current) trackReturn();
      else if (window.location.hash === "#/login") window.location.replace("#/");
      setAuthRoute(authRouteFromHash(window.location.hash));
      setPage(pageFromHash());
      setMigrationsView(viewFromHash());
      setHooksView(hooksViewFromHash());
      setPluginsView(pluginsViewFromHash());
      setRulesView(rulesViewFromHash(window.location.hash));
      setFilesView(filesViewFromHash(window.location.hash));
      const link = collectionLinkFromHash();
      if (link.name) {
        const c = collectionsRef.current.find((x) => x.name === link.name);
        if (c) {
          setSelectedId(c.id);
          setTab(link.tab ?? "records");
        }
      }
    };
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  /** Pulihkan satu rule ke nilai sebelum entri riwayat; dicatat sebagai perubahan baru (_logs). */
  async function restoreRule(entry: RuleLogEntry) {
    const target = collections.find((c) => c.id === entry.collectionId);
    if (!target) return;
    try {
      const res = await saveRules(target.id, { [entry.op]: entry.before }, "Memulihkan rule dari riwayat perubahan");
      setCollections((cs) => cs.map((c) => (c.id === target.id ? { ...res.collection, records: c.records, recordCount: c.recordCount } : c)));
      setNotice(`Rule ${entry.op} ${target.name} dipulihkan.`);
      reloadRuleLogs();
    } catch (e) {
      setNotice(`Rule tidak bisa dipulihkan: ${schemaErrorMessage(e)}`);
    }
  }

  /** Riwayat perubahan rule dari server (200 terbaru, `_logs`). */
  function reloadRuleLogs(signal?: AbortSignal) {
    fetchRuleHistory(signal).then(
      (r) => !signal?.aborted && setRuleLogs(r.logs),
      () => {},
    );
  }
  const reloadLogsRef = useRef(reloadRuleLogs);
  reloadLogsRef.current = reloadRuleLogs;
  useEffect(() => {
    if (!sessionId) return;
    const ctrl = new AbortController();
    reloadLogsRef.current(ctrl.signal);
    return () => ctrl.abort();
  }, [sessionId]);

  const selected = collections.find((c) => c.id === selectedId) ?? collections.find((c) => !c.isSystem) ?? collections[0];

  /** Muat daftar collection dari server. `prefer` (id) dipilih setelahnya bila masih ada. */
  async function loadCollections(prefer?: string, signal?: AbortSignal) {
    try {
      const list = await listCollections(signal);
      if (signal?.aborted) return;
      setCollections(list);
      setCollectionsState({ status: "ready" });
      setSnapshotBaseline((cur) => (cur.length ? cur : list));
      setSelectedId((cur) => {
        const linked = list.find((c) => c.name === collectionLinkFromHash().name)?.id;
        const want = prefer ?? (list.some((c) => c.id === cur) ? cur : linked);
        return want && list.some((c) => c.id === want) ? want : (list.find((c) => !c.isSystem) ?? list[0])?.id ?? "";
      });
    } catch (e) {
      if (signal?.aborted || (e instanceof DOMException && e.name === "AbortError")) return;
      setCollectionsState((cur) => (cur.status === "ready" ? cur : { status: "error", message: schemaErrorMessage(e) }));
    }
  }
  const loadRef = useRef(loadCollections);
  loadRef.current = loadCollections;

  // Collection (skema, rule, jumlah record) dari server setelah masuk; dimuat ulang saat sesi berganti.
  useEffect(() => {
    if (!sessionId) {
      setCollections([]);
      setCollectionsState({ status: "loading" });
      return;
    }
    const ctrl = new AbortController();
    setCollectionsState({ status: "loading" });
    loadRef.current(undefined, ctrl.signal);
    return () => ctrl.abort();
  }, [sessionId]);

  // Notifikasi singkat setelah simpan.
  useEffect(() => {
    if (!notice) return;
    const t = setTimeout(() => setNotice(null), 3500);
    return () => clearTimeout(t);
  }, [notice]);

  function updateCollection(updated: Collection) {
    setCollections((cs) => cs.map((c) => (c.id === updated.id ? updated : c)));
  }

  async function handleFormDone(r: CollectionFormResult) {
    const created = r.result.collection;
    await loadCollections(r.kind === "create" ? created?.id : undefined);
    if (r.kind === "create") {
      setTab("fields");
      // Dibuat dari Beranda pun langsung dibuka di halaman Collections.
      if (!window.location.hash.startsWith("#/collections")) window.location.hash = "#/collections";
      setNotice(withMigration(`Collection ${r.name} dibuat.`, r.result));
    } else {
      setNotice(withMigration(`Collection diganti menjadi ${r.name}.`, r.result));
    }
    setFormMode(null);
  }

  async function handleDeleted(target: Collection, res: { migration?: string; sql: string[]; dryRun: boolean; destructive: boolean }) {
    if (selectedId === target.id) {
      setSelectedId("");
      setTab("records");
    }
    await loadCollections();
    setDeleting(null);
    setNotice(withMigration(`Collection ${target.name} dihapus.`, res));
  }

  if (authRoute) {
    const { collection } = authRoute;
    if (authRoute.view === "register") return <RegisterPage collection={collection} />;
    if (authRoute.view === "forgot") return <ForgotPasswordPage collection={collection} initialEmail={authRoute.email} />;
    if (authRoute.view === "reset") return <ResetPasswordPage collection={collection} token={authRoute.token} />;
    return <VerifyEmailPage collection={collection} token={authRoute.token} initialEmail={authRoute.email} />;
  }

  if (boot.status === "loading") return <BootScreen />;
  if (boot.status === "error") return <BootScreen error={boot.error} onRetry={() => { resetBoot(); setBoot({ status: "loading" }); setBootKey((k) => k + 1); }} />;

  // Semua halaman admin butuh sesi superuser; hash tujuan dipertahankan sampai login berhasil.
  if (!session) {
    const signIn = () => {
      setSetupNeeded(false);
      setLoginReason(undefined);
      setOauthError(null);
      // Buka halaman yang dituju sebelum login; dari halaman publik (masuk/akun) ke Beranda.
      const to = takeReturnTo();
      if (to) window.location.hash = to;
      else if (isPublicHash(window.location.hash)) window.location.hash = "#/";
    };
    if (setupNeeded) {
      return (
        <SetupPage
          tokenRequired={setupTokenRequired}
          onDone={signIn}
          onAlreadySetUp={(message) => {
            setSetupNeeded(false);
            setLoginReason(message);
          }}
        />
      );
    }
    return <LoginPage reason={loginReason} returnTo={returnLabel(returnHash)} oauthError={oauthError} onLogin={signIn} />;
  }

  const signOut = () => logout();

  if (!forbidden && (collectionsState.status !== "ready" || !selected)) {
    return collectionsState.status === "error" ? (
      <BootScreen
        error={{ status: 500, message: "Collection tidak bisa dimuat", detail: collectionsState.message }}
        onRetry={() => {
          setCollectionsState({ status: "loading" });
          loadCollections();
        }}
      />
    ) : (
      <BootScreen label="Memuat collection…" />
    );
  }
  const lock = lockStatus(selected?.rules ?? { list: null, view: null, create: null, update: null, delete: null });
  const publicWrite = selected ? publicAccess(selected).write : [];

  return (
    <AdminLayout
      session={session}
      forbidden={forbidden}
      onLogout={signOut}
      banner={page === "migrations" || page === "overview" ? null : <MigrationBanner warnings={migrationWarnings({ migrations: migrationItems, baseline: snapshotBaseline, collections, settings: schemaSettings })} />}
      sidebar={
      <AppSidebar
        page={page}
        open={menuOpen}
        onClose={() => setMenuOpen(false)}
        account={
          <SessionMenu session={session} env={schemaSettings.env} refreshState={refreshState} onRefresh={() => renewSession()} onLogout={signOut} onNotice={setNotice} />
        }
      />
      }
    >

      {page === "overview" ? (
        <OverviewPage
          collections={collections}
          migrations={migrationItems}
          hookFiles={hookFiles}
          hookRuns={hookRuns}
          env={schemaSettings.env}
          canEditSchema={canEditSchema}
          schemaLockedReason={SCHEMA_LOCKED_REASON}
          onOpenCollection={(id) => {
            setSelectedId(id);
            setTab("records");
            window.location.hash = "#/collections";
          }}
          onCreateCollection={() => setFormMode({ kind: "create" })}
          onOpenMenu={() => setMenuOpen(true)}
        />
      ) : page === "hooks" ? (
        <HooksPage
          view={hooksView}
          files={hookFiles}
          collections={collections}
          executions={hookRuns}
          runtime={hooksRuntime}
          reloadEvents={hooksQ.data?.reloads ?? []}
          conflicts={hooksQ.data?.conflicts ?? []}
          enabled={hooksQ.data?.enabled ?? true}
          dir={hooksQ.data?.dir}
          loading={hooksQ.loading && !hooksQ.data}
          error={hooksQ.error}
          onRetry={hooksQ.reload}
          onRefreshLogs={execQ.reload}
          onReload={async () => {
            try {
              const st = await reloadHooks();
              hooksQ.setData(st);
              execQ.reload();
              const failed = st.files.filter((f) => f.status === "error").length;
              setNotice(failed ? `File di kb_hooks/ dimuat ulang; ${failed} file masih gagal.` : "File di kb_hooks/ dimuat ulang.");
            } catch (e) {
              setNotice(`Muat ulang gagal: ${e instanceof ApiError ? e.message : "server tidak menjawab."}`);
            }
          }}
          onRunJob={async (job) => {
            try {
              const res = await runCronNow(job.name);
              setNotice(res.status === "ok" ? `Job ${job.name} dijalankan (${res.durationMs} ms).` : `Job ${job.name} selesai dengan status ${res.status}${res.error ? `: ${res.error}` : ""}.`);
            } catch (e) {
              setNotice(`Job ${job.name} tidak dijalankan: ${e instanceof ApiError ? e.message : "server tidak menjawab."}`);
            }
            execQ.reload();
            hooksQ.reload();
          }}
          onOpenMenu={() => setMenuOpen(true)}
        />
      ) : page === "plugins" ? (
        <PluginsPage
          view={pluginsView}
          plugins={plugins}
          paymentLogs={paymentLogs}
          otpLogs={otpLogs}
          env={schemaSettings.env}
          onSaveConfig={async (name, patch) => {
            // Tiruan: nanti PATCH /api/admin/plugins/{name}/config. ?plugins=fail meniru server yang menolak.
            await new Promise((r) => setTimeout(r, 500));
            if (new URLSearchParams(window.location.search).get("plugins") === "fail") throw new Error("server tidak menjawab.");
            setPlugins((ps) => ps.map((p) => (p.name === name ? applyPatch(p, patch) : p)));
            setNotice(`Konfigurasi plugin ${name} disimpan.`);
          }}
          hookFiles={hookFiles}
          hookRuns={hookRuns}
          onToggle={async (name, enabled) => {
            // Tiruan: nanti PATCH /api/admin/plugins/{name} { enabled }. ?plugins=fail meniru server yang menolak.
            await new Promise((r) => setTimeout(r, 400));
            if (new URLSearchParams(window.location.search).get("plugins") === "fail") throw new Error("server tidak menjawab.");
            setPlugins((ps) => ps.map((p) => (p.name === name ? { ...p, enabled } : p)));
            const target = plugins.find((p) => p.name === name);
            const missing = target ? missingSettings(target).length : 0;
            setNotice(
              enabled && missing > 0
                ? `Plugin ${name} diaktifkan, tetapi ${missing} pengaturan wajib belum terisi.`
                : `Plugin ${name} ${enabled ? "diaktifkan" : "dinonaktifkan"}.`,
            );
          }}
          onOpenMenu={() => setMenuOpen(true)}
        />
      ) : page === "migrations" ? (
        <MigrationsPage
          actor={session.record.email}
          ruleLogs={ruleLogs}
          collections={collections}
          settings={schemaSettings}
          onSettingsChange={setSchemaSettings}
          view={migrationsView}
          items={migrationItems}
          onItemsChange={setMigrationItems}
          baseline={snapshotBaseline}
          onBaselineChange={setSnapshotBaseline}
          onOpenMenu={() => setMenuOpen(true)}
        />
      ) : page === "admins" ? (
        <AdminAccessPage session={session} env={schemaSettings.env} onOpenMenu={() => setMenuOpen(true)} onNotice={setNotice} onSelfRemoved={() => clearSession("revoked")} />
      ) : page === "quickstart" ? (
        <QuickstartPage onOpenMenu={() => setMenuOpen(true)} collections={collections} migrations={migrationItems} />
      ) : page === "realtime" ? (
        <RealtimePage collections={collections} onOpenMenu={() => setMenuOpen(true)} />
      ) : page === "files" ? (
        <FilesPage view={filesView} collections={collections} onNotice={setNotice} onOpenMenu={() => setMenuOpen(true)} />
      ) : page === "rules" ? (
        <RulesPage
          collections={collections}
          logs={ruleLogs}
          view={rulesView.view}
          historyCollection={rulesView.collection}
          onRestore={restoreRule}
          onOpenMenu={() => setMenuOpen(true)}
        />
      ) : page === "api-explorer" ? (
        <ApiExplorer collections={collections} onCollectionsChange={setCollections} onOpenMenu={() => setMenuOpen(true)} />
      ) : (
        <>
          <div className="hidden w-64 shrink-0 lg:block">
            <CollectionList
              collections={collections}
              selectedId={selected.id}
              onSelect={setSelectedId}
              onCreate={() => setFormMode({ kind: "create" })}
              createDisabledReason={canEditSchema ? undefined : SCHEMA_LOCKED_REASON}
            />
          </div>

          <main className="flex min-w-0 flex-1 flex-col">
            {/* Bar atas khusus layar sempit: tombol menu + pemilih collection */}
            <div className="flex items-center gap-2 border-b border-border bg-surface px-3 py-2 lg:hidden">
              <button
                type="button"
                onClick={() => setMenuOpen(true)}
                className="rounded-md p-1.5 text-fg-muted hover:bg-surface-muted hover:text-fg"
                aria-label="Buka menu"
                aria-expanded={menuOpen}
              >
                <Menu className="size-5" />
              </button>
              <label htmlFor="collection-picker" className="sr-only">
                Pilih collection
              </label>
              <select
                id="collection-picker"
                value={selected.id}
                onChange={(e) => setSelectedId(e.target.value)}
                className="h-8 min-w-0 flex-1 rounded-md border border-border bg-surface px-2 font-mono text-[13px]"
              >
                {collections.map((c) => (
                  <option key={c.id} value={c.id}>
                    {c.name} ({c.recordCount ?? c.records.length})
                  </option>
                ))}
              </select>
              <Button
                size="icon"
                variant="primary"
                onClick={() => setFormMode({ kind: "create" })}
                disabled={!canEditSchema}
                title={canEditSchema ? undefined : SCHEMA_LOCKED_REASON}
                aria-label="Collection baru"
              >
                <Plus aria-hidden="true" />
              </Button>
            </div>

            {/* Header collection */}
            <header className="border-b border-border bg-surface px-4 pt-4">
              <div className="flex flex-wrap items-center gap-2">
                <CollectionTypeIcon collection={selected} className="size-5 text-fg-muted" />
                <h1 className="min-w-0 font-mono text-xl font-semibold break-all">{selected.name}</h1>
                <Badge tone={selected.type === "auth" ? "info" : "neutral"}>{typeLabel[selected.type]}</Badge>
                {selected.isSystem && <Badge tone="accent">sistem</Badge>}
            <button
              type="button"
              onClick={() => setTab("rules")}
              title={lock.description}
              className="rounded-full focus-visible:outline-2 focus-visible:outline-primary"
              aria-label={`Status rule: ${lock.label}. ${lock.description} Buka tab Rules.`}
            >
              <Badge tone={lock.level === "locked" ? "accent" : lock.level === "open" ? "primary" : "info"}>
                {lock.level === "locked" ? <Lock className="size-3" aria-hidden="true" /> : <LockOpen className="size-3" aria-hidden="true" />}
                {lock.level === "partial" ? `${lock.locked.length}/5 terkunci` : lock.label}
              </Badge>
            </button>
            <PublicBadge collection={selected} onClick={() => setTab("rules")} />
                <span className="text-xs text-fg-muted">
                  <span className="font-mono">{selected.fields.length}</span> field ·{" "}
                  <span className="font-mono">{selected.recordCount ?? selected.records.length}</span> record
                </span>
                <Button
                  className="ml-auto"
                  onClick={() => setFormMode({ kind: "rename", collection: selected })}
                  disabled={selected.isSystem || !canEditSchema}
                  title={selected.isSystem ? "Collection sistem tidak bisa diganti namanya" : !canEditSchema ? SCHEMA_LOCKED_REASON : undefined}
                >
                  <Pencil aria-hidden="true" />
                  Ubah nama
                </Button>
                <Button
                  className="text-danger hover:text-danger"
                  onClick={() => setDeleting(selected)}
                  disabled={selected.isSystem || !canEditSchema}
                  title={selected.isSystem ? "Collection sistem tidak bisa dihapus" : !canEditSchema ? SCHEMA_LOCKED_REASON : undefined}
                >
                  <Trash2 aria-hidden="true" />
                  Hapus
                </Button>
              </div>
              <div role="tablist" aria-label="Bagian collection" className="mt-3 -mb-px flex gap-1 overflow-x-auto">
                {tabs.map((t) => (
                  <button
                    key={t.id}
                    type="button"
                    role="tab"
                    id={`tab-${t.id}`}
                    aria-selected={tab === t.id}
                    aria-controls={`panel-${t.id}`}
                    onClick={() => setTab(t.id)}
                    className={cn(
                      "shrink-0 border-b-2 px-3 py-2 text-[13px] font-medium whitespace-nowrap transition-colors",
                      tab === t.id ? "border-primary text-primary" : "border-transparent text-fg-muted hover:text-fg",
                    )}
                  >
                    {t.label}
                  </button>
                ))}
              </div>
            </header>

            {publicWrite.length > 0 && tab !== "rules" && (
              <div role="status" className="flex flex-wrap items-center gap-2 border-b border-danger/30 bg-danger-soft px-4 py-2 text-xs text-danger">
                <AlertTriangle className="size-3.5 shrink-0" aria-hidden="true" />
                <span>
                  <span className="font-semibold">Siapa pun bisa {publicWrite.join(", ")} record di collection ini.</span> Rule{" "}
                  <span className="font-mono">@public</span> pada operasi tulis berlaku juga untuk pengunjung tanpa login.
                </span>
                <button type="button" onClick={() => setTab("rules")} className="ml-auto font-semibold underline underline-offset-2 hover:no-underline">
                  Periksa rule
                </button>
              </div>
            )}
            {lock.level === "locked" && tab !== "rules" && (
              <div className="flex flex-wrap items-center gap-2 border-b border-accent/30 bg-accent-soft px-4 py-2 text-xs text-accent">
                <Lock className="size-3.5 shrink-0" aria-hidden="true" />
                <span>
                  <span className="font-semibold">Collection ini masih terkunci.</span> Semua rule kosong, jadi API hanya melayani superuser — request lain
                  dibalas 200 kosong, 403, atau 404.
                </span>
                <button type="button" onClick={() => setTab("rules")} className="ml-auto font-semibold underline underline-offset-2 hover:no-underline">
                  Atur rule
                </button>
              </div>
            )}

            <div role="tabpanel" id={`panel-${tab}`} aria-labelledby={`tab-${tab}`} className="flex min-h-0 flex-1 flex-col">
              {/* key: reset pencarian/urutan/halaman saat ganti collection */}
              {tab === "records" && (
                <RecordsTable
                  key={selected.id}
                  collection={selected}
                  collections={collections}
                  onRecordsChanged={() => loadCollections()}
                  onNotice={setNotice}
                />
              )}
              {tab === "fields" && (
                <FieldsView collection={selected} collections={collections} env={schemaSettings.env} onSchemaChanged={() => loadCollections()} onNotice={setNotice} schemaLocked={!canEditSchema} />
              )}
              {tab === "rules" && (
            <RulesEditor
                key={selected.id}
                collection={selected}
                collections={collections}
                logs={ruleLogs.filter((l) => l.collectionId === selected.id)}
                env={schemaSettings.env}
                onSaved={(c) => {
                  setCollections((cs) => cs.map((x) => (x.id === c.id ? { ...c, records: x.records, recordCount: x.recordCount } : x)));
                  reloadRuleLogs();
                }}
                onNotice={setNotice}
              />
          )}
              {tab === "api" && <ApiPreview key={selected.id} collection={selected} />}
            </div>
          </main>
        </>
      )}

      <DeleteCollectionDialog collection={deleting} collections={collections} env={schemaSettings.env} onClose={() => setDeleting(null)} onDone={handleDeleted} />
      <CollectionFormDialog mode={formMode} collections={collections} env={schemaSettings.env} onClose={() => setFormMode(null)} onDone={handleFormDone} />

      <div aria-live="polite" className="pointer-events-none fixed right-4 bottom-4 z-50">
        {notice && (
          <p className="flex items-center gap-2 rounded-md bg-sidebar px-3 py-2 text-[13px] text-white shadow-lg">
            <CheckCircle2 className="size-4 text-primary-soft" aria-hidden="true" />
            {notice}
          </p>
        )}
      </div>
    </AdminLayout>
  );
}
