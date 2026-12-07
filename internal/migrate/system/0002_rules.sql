-- Penyimpanan access rules.
-- _collections.rules wajib berbentuk {"list","view","create","update","delete"}; setiap nilai
-- null (hanya superuser) atau string (ekspresi rule, "@public" = terbuka). Database menolak
-- bentuk lain, jadi rule tidak pernah bisa "terbuka" karena data rusak.
ALTER TABLE _collections DROP CONSTRAINT IF EXISTS _collections_rules_shape;
ALTER TABLE _collections ADD CONSTRAINT _collections_rules_shape CHECK (
  jsonb_typeof(rules) = 'object'
  AND rules ?& ARRAY['list', 'view', 'create', 'update', 'delete']
  AND (rules - ARRAY['list', 'view', 'create', 'update', 'delete']) = '{}'::jsonb
  AND jsonb_typeof(rules -> 'list') IN ('null', 'string')
  AND jsonb_typeof(rules -> 'view') IN ('null', 'string')
  AND jsonb_typeof(rules -> 'create') IN ('null', 'string')
  AND jsonb_typeof(rules -> 'update') IN ('null', 'string')
  AND jsonb_typeof(rules -> 'delete') IN ('null', 'string')
);

-- Riwayat perubahan rule disimpan di _logs (satu baris per operasi yang berubah) dengan
-- data = {"kind":"rule_change","collectionId","op","before","after","actor"}.
CREATE INDEX IF NOT EXISTS _logs_rule_changes_idx
  ON _logs ((data ->> 'collectionId'), created_at DESC)
  WHERE data ->> 'kind' = 'rule_change';
