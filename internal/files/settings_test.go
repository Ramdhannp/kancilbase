package files_test

import (
	"context"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/files"
	"github.com/Ramdhannp/kancilbase/internal/storage"
)

func TestLoadStorageSettingsIgnoresBadRows(t *testing.T) {
	svc, pool := newService(t, -1)
	ctx := context.Background()
	for k, v := range map[string]string{
		"storage.driver":               `"ftp"`,   // tak dikenal → bawaan
		"storage.max_size_mb":          `500`,     // di luar jangkauan → bawaan
		"storage.postgres.max_size_mb": `2.5`,     // pecahan → bawaan
		"storage.s3.bucket":            `"b-ok1"`, // sah
		"storage.s3.path_style":        `"ya"`,    // bukan bool → bawaan
		"storage.s3.endpoint":          `{"x":1}`, // bukan string → kosong
		"storage.s3.region":            `"  ap-1 "`,
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO _settings (key, value) VALUES ($1, $2::jsonb)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	_ = svc
	st, err := files.LoadStorageSettings(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	def := files.DefaultStorageSettings()
	if st.Driver != def.Driver || st.MaxSizeMB != def.MaxSizeMB || st.PostgresMaxSizeMB != def.PostgresMaxSizeMB ||
		st.S3.PathStyle || st.S3.Endpoint != "" || st.S3.Bucket != "b-ok1" || st.S3.Region != "ap-1" {
		t.Fatalf("%+v", st)
	}
}

func TestUploadLimitSourceAndUnavailableDefault(t *testing.T) {
	svc, pool := newService(t, -1)
	local, _ := svc.Storage.For(storage.DriverLocal)
	rt := &files.Runtime{Pool: pool, Local: local}
	svc.Runtime = rt
	ctx := context.Background()
	set := func(key, val string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO _settings (key, value) VALUES ($1, $2::jsonb) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, key, val); err != nil {
			t.Fatal(err)
		}
		rt.Invalidate()
	}
	check := func(label string, field int64, wantBytes int64, wantSrc files.SizeSource) {
		t.Helper()
		l, err := svc.UploadLimit(ctx, field)
		if err != nil || l.Bytes != wantBytes || l.Source != wantSrc {
			t.Fatalf("%s: %+v %v", label, l, err)
		}
	}
	const mb = 1 << 20
	check("bawaan", 10*mb, 10*mb, files.SizeField)
	set("storage.max_size_mb", `4`)
	check("global lebih kecil", 10*mb, 4*mb, files.SizeGlobal)
	check("seri → field", 4*mb, 4*mb, files.SizeField)
	set("storage.driver", `"postgres"`)
	set("storage.postgres.max_size_mb", `3`)
	check("postgres terkecil", 10*mb, 3*mb, files.SizePostgres)
	check("seri postgres vs field → field", 3*mb, 3*mb, files.SizeField)
	set("storage.postgres.max_size_mb", `4`)
	check("seri postgres vs global → global", 10*mb, 4*mb, files.SizeGlobal)
	// Batas Postgres tidak berlaku bila driver bawaan bukan Postgres.
	set("storage.driver", `"local"`)
	set("storage.postgres.max_size_mb", `1`)
	check("local mengabaikan batas postgres", 10*mb, 4*mb, files.SizeGlobal)
	// Driver terpilih tidak tersedia → error, bukan batas.
	set("storage.driver", `"s3"`)
	if _, err := svc.UploadLimit(ctx, 10*mb); err == nil {
		t.Fatal("driver s3 tanpa konfigurasi harus error")
	}
}
