-- kancil:migration v1
-- summary: notes: fields +attachment
-- destructive: false

ALTER TABLE "notes" ADD COLUMN "attachment" text;

-- kancil:down
-- ALTER TABLE "notes" DROP COLUMN "attachment";

-- kancil:metadata
-- {"collection":"notes","id":"65ff6891-eebe-4b92-9775-f2e1db5b5482","op":"update","before":{"fields":[{"name":"id","type":"text","required":true,"system":true},{"name":"title","type":"text","required":true},{"name":"body","type":"text"},{"name":"owner","type":"relation","required":true,"relationTo":"users"},{"name":"created_at","type":"date","system":true},{"name":"updated_at","type":"date","system":true}]},"after":{"fields":[{"name":"id","type":"text","required":true,"system":true},{"name":"title","type":"text","required":true},{"name":"body","type":"text"},{"name":"owner","type":"relation","required":true,"relationTo":"users"},{"name":"attachment","type":"file","maxSizeMB":2,"mimeTypes":["image/*","application/pdf","text/plain"]},{"name":"created_at","type":"date","system":true},{"name":"updated_at","type":"date","system":true}]}}
