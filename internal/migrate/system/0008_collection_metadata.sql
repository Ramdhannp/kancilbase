-- Skema metadata collection & field (PRD 6.1).
--
-- Seperti rules (0002), bentuk _collections.fields dan _collections.indexes dijaga database,
-- jadi metadata rusak tidak bisa tersimpan lewat jalur mana pun (admin UI, migrasi, SQL manual).

-- fields: array objek; setiap objek wajib punya "name" (identifier) dan "type" yang dikenal,
-- nama tidak boleh dobel, dan atribut opsional harus bertipe benar.
CREATE OR REPLACE FUNCTION _kb_fields_valid(fields jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
  SELECT jsonb_typeof(fields) = 'array'
    AND NOT EXISTS (
      SELECT 1 FROM jsonb_array_elements(fields) AS f
      WHERE jsonb_typeof(f) <> 'object'
         OR jsonb_typeof(f -> 'name') IS DISTINCT FROM 'string'
         OR (f ->> 'name') !~ '^[a-z][a-z0-9_]{0,62}$'
         OR (f ->> 'type') IS NULL
         OR (f ->> 'type') NOT IN ('text', 'number', 'bool', 'date', 'json', 'relation', 'file', 'select')
         OR (f ? 'required' AND jsonb_typeof(f -> 'required') <> 'boolean')
         OR (f ? 'hidden' AND jsonb_typeof(f -> 'hidden') <> 'boolean')
         OR (f ? 'system' AND jsonb_typeof(f -> 'system') <> 'boolean')
         OR (f ? 'options' AND jsonb_typeof(f -> 'options') <> 'array')
         OR (f ? 'mimeTypes' AND jsonb_typeof(f -> 'mimeTypes') <> 'array')
         OR (f ? 'maxSizeMB' AND jsonb_typeof(f -> 'maxSizeMB') <> 'number')
         OR ((f ->> 'type') = 'relation' AND COALESCE(f ->> 'relationTo', '') = '')
    )
    AND (SELECT count(*) = count(DISTINCT e ->> 'name') FROM jsonb_array_elements(fields) AS e);
$$;

ALTER TABLE _collections DROP CONSTRAINT IF EXISTS _collections_fields_shape;
ALTER TABLE _collections ADD CONSTRAINT _collections_fields_shape CHECK (_kb_fields_valid(fields));

-- indexes: array string (definisi index tambahan).
ALTER TABLE _collections DROP CONSTRAINT IF EXISTS _collections_indexes_shape;
ALTER TABLE _collections ADD CONSTRAINT _collections_indexes_shape CHECK (
  jsonb_typeof(indexes) = 'array'
  AND NOT jsonb_path_exists(indexes, '$[*] ? (@.type() != "string")')
);

-- name: identifier Postgres; awalan "_" hanya untuk collection sistem.
ALTER TABLE _collections DROP CONSTRAINT IF EXISTS _collections_name_format;
ALTER TABLE _collections ADD CONSTRAINT _collections_name_format CHECK (
  name ~ '^[a-z_][a-z0-9_]{0,62}$' AND (left(name, 1) <> '_' OR is_system)
);

-- _kb_can_cast: apakah teks bisa di-cast ke tipe Postgres tertentu. Dipakai untuk menghitung
-- nilai yang akan gagal sebelum ALTER COLUMN ... TYPE (Postgres 14/15 belum punya pg_input_is_valid).
CREATE OR REPLACE FUNCTION _kb_can_cast(value text, target text) RETURNS boolean
LANGUAGE plpgsql STABLE AS $$
BEGIN
  IF target NOT IN ('double precision', 'boolean', 'timestamptz', 'jsonb') THEN
    RAISE EXCEPTION 'tipe tujuan tidak didukung: %', target;
  END IF;
  EXECUTE format('SELECT %L::%s', value, target);
  RETURN true;
EXCEPTION
  WHEN data_exception THEN RETURN false; -- termasuk invalid_text_representation & datetime overflow
END;
$$;
