import { KancilBase, LocalStorageAuthStore, isKancilError, type RealtimeEvent, type RecordOf } from "kancilbase";
import "./style.css";

/** Bentuk collection `notes` (lihat migrations/). `attachment` berisi id berkas, bukan URL. */
interface Note {
  title: string;
  body: string | null;
  owner: string;
  attachment: string | null;
}
type NoteRecord = RecordOf<Note>;

// Kosong = satu origin dengan halaman (dev server Vite meneruskan /api ke kancil dev).
// Isi VITE_KANCIL_URL bila API ada di origin lain (server perlu --cors-origins).
const pb = new KancilBase(import.meta.env.VITE_KANCIL_URL ?? "", { authStore: new LocalStorageAuthStore() });
const notes = pb.collection<Note>("notes");
const users = pb.collection("users");

const app = document.getElementById("app") as HTMLElement;
let items: NoteRecord[] = [];
let stopRealtime: (() => void) | null = null;
let editingId: string | null = null;
let flash = "";
let rtStatus = "idle";

const esc = (s: unknown) =>
  String(s ?? "").replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c] as string);
const errText = (e: unknown) => {
  if (isKancilError(e)) {
    const fields = Object.entries(e.fieldErrors ?? {}).map(([k, v]) => `${k}: ${v}`);
    return fields.length ? `${e.message} (${fields.join("; ")})` : e.message;
  }
  return e instanceof Error ? e.message : String(e);
};
const me = () => pb.authStore.get()?.record as { id: string; email: string } | undefined;

// ---------- data ----------

async function loadNotes(): Promise<void> {
  // Rule `list` (owner = @request.auth.id) membuat server hanya mengembalikan catatan milik sendiri.
  const page = await notes.getList(1, 100, { sort: "-created_at" });
  items = page.items;
}

function applyEvent(e: RealtimeEvent<Note>): void {
  const i = items.findIndex((n) => n.id === e.record.id);
  if (e.action === "delete") {
    if (i >= 0) items.splice(i, 1);
  } else if (i >= 0) {
    items[i] = e.record;
  } else if (e.action === "create") {
    items.unshift(e.record);
  }
  render();
}

function startRealtime(): void {
  stopRealtime?.();
  stopRealtime = notes.subscribe(
    "*",
    applyEvent,
    {
      // Server tak bisa memutar ulang semua event yang terlewat: muat ulang lewat REST.
      onReset: () => void loadNotes().then(render),
      onError: (e) => { flash = `Realtime berhenti: ${errText(e)}`; render(); },
    },
  );
}

pb.realtime.onStatus((s) => { rtStatus = s; const el = document.getElementById("rt"); if (el) el.textContent = statusLabel(); });
const statusLabel = () => (rtStatus === "connected" ? "● realtime tersambung" : `○ realtime: ${rtStatus}`);

async function enter(): Promise<void> {
  try {
    await loadNotes();
    startRealtime();
  } catch (e) {
    flash = errText(e);
  }
  render();
}

pb.authStore.onChange((session) => {
  if (session) return; // login ditangani form; sesi habis/logout → kembali ke layar masuk
  stopRealtime?.();
  stopRealtime = null;
  items = [];
  render();
});

// ---------- tampilan ----------

function render(): void {
  const user = me();
  app.innerHTML = user ? notesView(user.email) : authView();
  if (user) { bindNotes(); void fillAttachments(); } else bindAuth();
}

function authView(): string {
  return `
  <main class="card narrow">
    <h1>Catatan</h1>
    <p class="muted">Contoh aplikasi KancilBase: login, catatan milik sendiri, realtime, dan lampiran berkas.</p>
    ${flash ? `<p class="error" role="alert">${esc(flash)}</p>` : ""}
    <form id="auth" class="stack">
      <label>Email <input name="email" type="email" autocomplete="username" required value="ani@contoh.id" /></label>
      <label>Kata sandi <input name="password" type="password" autocomplete="current-password" minlength="8" required value="rahasia-panjang-123" /></label>
      <div class="row">
        <button type="submit" data-mode="login">Masuk</button>
        <button type="submit" data-mode="signup" class="secondary">Daftar</button>
      </div>
    </form>
  </main>`;
}

function bindAuth(): void {
  const form = document.getElementById("auth") as HTMLFormElement;
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const mode = (ev.submitter as HTMLElement | null)?.dataset.mode;
    const data = new FormData(form);
    const email = String(data.get("email"));
    const password = String(data.get("password"));
    flash = "";
    try {
      if (mode === "signup") await users.create({ email, password, passwordConfirm: password });
      await users.authWithPassword(email, password);
      await enter();
    } catch (e) {
      flash = errText(e);
      render();
    }
  });
}

function notesView(email: string): string {
  return `
  <main class="card">
    <header class="bar">
      <h1>Catatan</h1>
      <span class="muted">${esc(email)} · <span id="rt">${esc(statusLabel())}</span></span>
      <button id="logout" class="secondary">Keluar</button>
    </header>
    ${flash ? `<p class="error" role="alert">${esc(flash)}</p>` : ""}
    <form id="new" class="stack">
      <input name="title" placeholder="Judul catatan" required maxlength="200" />
      <textarea name="body" placeholder="Isi (opsional)" rows="2"></textarea>
      <div class="row">
        <input name="file" type="file" aria-label="Lampiran" />
        <button type="submit">Tambah</button>
      </div>
    </form>
    <ul class="notes">${items.map(noteView).join("") || '<li class="muted">Belum ada catatan.</li>'}</ul>
  </main>`;
}

function noteView(n: NoteRecord): string {
  if (n.id === editingId) {
    return `<li data-id="${esc(n.id)}"><form class="stack edit">
      <input name="title" value="${esc(n.title)}" required maxlength="200" />
      <textarea name="body" rows="2">${esc(n.body)}</textarea>
      <div class="row"><button type="submit">Simpan</button><button type="button" data-act="cancel" class="secondary">Batal</button></div>
    </form></li>`;
  }
  return `<li data-id="${esc(n.id)}">
    <div class="note-head"><strong>${esc(n.title)}</strong>
      <span><button data-act="edit" class="link">ubah</button> <button data-act="delete" class="link danger">hapus</button></span></div>
    ${n.body ? `<p>${esc(n.body)}</p>` : ""}
    ${n.attachment ? `<div class="attachment" data-file="${esc(n.attachment)}"><span class="muted">memuat lampiran…</span></div>` : ""}
  </li>`;
}

/** URL berkas privat bertanda tangan & berumur pendek: diminta lewat SDK (di-cache sampai mendekati kedaluwarsa). */
async function fillAttachments(): Promise<void> {
  for (const el of document.querySelectorAll<HTMLElement>("[data-file]")) {
    try {
      const url = await pb.files.getUrl(el.dataset.file as string);
      // Server tidak punya endpoint metadata publik: coba tampilkan sebagai gambar, bila gagal jadikan tautan unduh.
      const link = `<a href="${esc(url)}" target="_blank" rel="noopener">unduh lampiran</a>`;
      el.innerHTML = `<a href="${esc(url)}" target="_blank" rel="noopener"><img src="${esc(url)}" alt="lampiran" /></a>`;
      el.querySelector("img")?.addEventListener("error", () => { el.innerHTML = link; });
    } catch (e) {
      el.innerHTML = `<span class="error">lampiran: ${esc(errText(e))}</span>`;
    }
  }
}

function bindNotes(): void {
  document.getElementById("logout")?.addEventListener("click", async () => {
    flash = "";
    await users.logout();
  });

  const form = document.getElementById("new") as HTMLFormElement;
  form.addEventListener("submit", async (ev) => {
    ev.preventDefault();
    const data = new FormData(form);
    const file = data.get("file") as File | null;
    flash = "";
    try {
      // 1) unggah (status pending), 2) pasang id berkasnya ke field `attachment`.
      const attachment = file && file.size > 0 ? (await pb.files.upload("notes", "attachment", file)).id : null;
      // Rule create meminta owner = akun yang login, jadi owner dikirim eksplisit.
      await notes.create({ title: String(data.get("title")), body: String(data.get("body") || "") || null, owner: me()!.id, attachment });
      form.reset();
      // Catatan baru masuk daftar lewat event realtime (applyEvent), tanpa memuat ulang.
    } catch (e) {
      flash = errText(e);
      render();
    }
  });

  for (const li of document.querySelectorAll<HTMLLIElement>("ul.notes > li[data-id]")) {
    const id = li.dataset.id as string;
    li.addEventListener("click", async (ev) => {
      const act = (ev.target as HTMLElement).dataset.act;
      if (act === "edit") { editingId = id; render(); }
      else if (act === "cancel") { editingId = null; render(); }
      else if (act === "delete" && confirm("Hapus catatan ini?")) {
        try { await notes.delete(id); } catch (e) { flash = errText(e); render(); }
      }
    });
    li.querySelector<HTMLFormElement>("form.edit")?.addEventListener("submit", async (ev) => {
      ev.preventDefault();
      const data = new FormData(ev.target as HTMLFormElement);
      try {
        await notes.update(id, { title: String(data.get("title")), body: String(data.get("body") || "") || null });
        // Event realtime bisa tiba lebih dulu dari respons PATCH: render ulang setelah mode ubah ditutup.
        editingId = null;
        render();
      } catch (e) {
        flash = errText(e);
        render();
      }
    });
  }
}

// ---------- mulai ----------
if (me()) void enter();
else render();
