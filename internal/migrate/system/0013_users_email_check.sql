-- Email pengguna tidak boleh kosong / berspasi di tepi, sama seperti _superusers (0006).
-- Keunikan tetap lewat index lower(email). NOT VALID: baris lama tidak dipindai, hanya baris
-- baru dan yang diubah yang diperiksa, jadi upgrade tidak gagal karena data lama.
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_email_check;
ALTER TABLE users ADD CONSTRAINT users_email_check CHECK (email <> '' AND email = btrim(email)) NOT VALID;
