import { api } from "@/lib/http";

// Klien API pengaturan: /api/admin/settings/{email,oauth2,logs,storage,schema}.

export type SmtpTls = "starttls" | "tls" | "none";

export interface EmailTemplates {
  verificationSubject: string;
  verificationBody: string;
  resetSubject: string;
  resetBody: string;
}

export interface EmailSettings {
  appUrl: string;
  host: string;
  port: number;
  tls: SmtpTls;
  from: string;
  fromName: string;
  /** Username/password SMTP dari environment: hanya status, tidak pernah nilainya. */
  credentialsConfigured: boolean;
  configured: boolean;
  /** Nama pengaturan yang masih kurang agar email bisa terkirim. */
  missing: string[];
  templates: EmailTemplates;
  defaults: EmailTemplates;
  variables: string[];
}

export const fetchEmailSettings = (signal?: AbortSignal) => api.get<EmailSettings>("/api/admin/settings/email", { signal });

export type EmailPatch = Partial<Pick<EmailSettings, "appUrl" | "host" | "port" | "tls" | "from" | "fromName">> & { templates?: Partial<EmailTemplates> };

export const saveEmailSettings = (p: EmailPatch) => api.patch<EmailSettings>("/api/admin/settings/email", p);

/** POST …/email/test: 200 {ok:true} atau 502 dengan `data.stage` (tahap yang gagal). */
export const sendTestEmail = (to: string) => api.post<{ ok: true }>("/api/admin/settings/email/test", { to });

export interface OAuthProvider {
  name: string;
  label: string;
  enabled: boolean;
  clientId: string;
  /** Secret sudah tersimpan (nilainya tidak pernah dikirim balik). */
  hasSecret: boolean;
  configured: boolean;
}

export interface OAuthSettings {
  redirectUrl: string;
  providers: OAuthProvider[];
}

export const fetchOAuthSettings = (signal?: AbortSignal) => api.get<OAuthSettings>("/api/admin/settings/oauth2", { signal });

export type OAuthPatch = Record<string, { enabled?: boolean; clientId?: string; clientSecret?: string }>;

export const saveOAuthSettings = (p: OAuthPatch) => api.patch<OAuthSettings>("/api/admin/settings/oauth2", p);

export interface LogSettings {
  /** 0 = simpan selamanya. */
  retentionDays: number;
  default: number;
  min: number;
  max: number;
}

export const fetchLogSettings = (signal?: AbortSignal) => api.get<LogSettings>("/api/admin/settings/logs", { signal });

export const saveLogSettings = (retentionDays: number) => api.patch<LogSettings>("/api/admin/settings/logs", { retentionDays });

export interface SchemaSettingsView {
  env: string;
  allowSchemaChanges: boolean;
  allowSchemaChangesInProduction: boolean;
  writeMigrationFiles: boolean;
  migrationsDir: string;
}

export const fetchSchemaView = (signal?: AbortSignal) => api.get<SchemaSettingsView>("/api/admin/settings/schema", { signal });

export interface StorageView {
  driver: string;
  maxSizeMB: number;
  postgresMaxSizeMB: number;
  s3: { endpoint: string; region: string; bucket: string; prefix: string; pathStyle: boolean; credentialsConfigured: boolean };
  available: string[];
  effectiveMB: number;
  warnings: { code: string; message: string }[];
}

export const fetchStorageView = (signal?: AbortSignal) => api.get<StorageView>("/api/admin/settings/storage", { signal });
