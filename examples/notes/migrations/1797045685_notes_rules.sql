-- kancil:migration v1
-- summary: notes: rules
-- destructive: false

-- kancil:metadata
-- {"collection":"notes","id":"65ff6891-eebe-4b92-9775-f2e1db5b5482","op":"update","before":{"rules":{"list":null,"view":null,"create":null,"update":null,"delete":null}},"after":{"rules":{"list":"owner = @request.auth.id","view":"owner = @request.auth.id","create":"@request.auth.id != \"\" \u0026\u0026 @request.body.owner = @request.auth.id","update":"owner = @request.auth.id","delete":"owner = @request.auth.id"}}}
