-- kancil:migration v1
-- summary: create notes
-- destructive: false

CREATE TABLE "notes" (
  "id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  "created_at" timestamptz NOT NULL DEFAULT now(),
  "updated_at" timestamptz NOT NULL DEFAULT now()
);

-- kancil:down
-- DROP TABLE "notes";

-- kancil:metadata
-- {"collection":"notes","id":"65ff6891-eebe-4b92-9775-f2e1db5b5482","op":"create","after":{"name":"notes","type":"base","fields":[{"name":"id","type":"text","required":true,"system":true},{"name":"created_at","type":"date","system":true},{"name":"updated_at","type":"date","system":true}],"rules":{"list":null,"view":null,"create":null,"update":null,"delete":null},"indexes":[]}}
