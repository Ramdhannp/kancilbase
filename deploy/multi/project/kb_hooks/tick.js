// Job uji multi-instance: tiap menit menulis satu baris. Bila dua instance sama-sama menjalankannya,
// jadwal yang sama muncul dua kali di mi_ticks dan skenario cron gagal.
cronAdd("mi_tick", "* * * * *", (e) => {
  $app.db().exec("INSERT INTO mi_ticks (job, scheduled_at) VALUES ($1, $2)", e.name, String(e.scheduledAt));
});
