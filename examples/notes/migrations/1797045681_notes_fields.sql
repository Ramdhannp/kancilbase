-- kancil:migration v1
-- summary: notes: fields +title
-- destructive: false

ALTER TABLE "notes" ADD COLUMN "title" text NOT NULL;

-- kancil:down
-- ALTER TABLE "notes" DROP COLUMN "title";

-- kancil:metadata
-- {"collection":"notes","id":"65ff6891-eebe-4b92-9775-f2e1db5b5482","op":"update","before":{"fields":[{"name":"id","type":"text","required":true,"system":true},{"name":"created_at","type":"date","system":true},{"name":"updated_at","type":"date","system":true}]},"after":{"fields":[{"name":"id","type":"text","required":true,"system":true},{"name":"title","type":"text","required":true},{"name":"created_at","type":"date","system":true},{"name":"updated_at","type":"date","system":true}]}}
