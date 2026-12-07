package db_test

import (
	"context"
	"testing"

	"github.com/Ramdhannp/kancilbase/internal/db"
	"github.com/Ramdhannp/kancilbase/internal/testutil"
)

func TestOpenChecksVersion(t *testing.T) {
	_, url := testutil.NewDB(t)
	pool, err := db.Open(context.Background(), url)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	pool.Close()
}

func TestOpenRequiresURL(t *testing.T) {
	if _, err := db.Open(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty url")
	}
}
