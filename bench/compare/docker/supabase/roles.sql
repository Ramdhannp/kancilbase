-- Sama dengan volumes/db/roles.sql resmi Supabase, dipersempit ke peran yang dipakai komponen yang dijalankan.
\set pgpass `echo "$POSTGRES_PASSWORD"`

ALTER USER authenticator WITH PASSWORD :'pgpass';
ALTER USER supabase_auth_admin WITH PASSWORD :'pgpass';
