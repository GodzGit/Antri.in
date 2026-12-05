package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

func konteks(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func namaUnik(prefix string) string {
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}

func postgresUji(t *testing.T, migrasi ...string) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL kosong, integration test PostgreSQL dilewati")
	}
	ctx := konteks(t)

	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("koneksi postgres: %v", err)
	}
	t.Cleanup(admin.Close)

	skema := namaUnik("uji")
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+skema); err != nil {
		t.Fatalf("membuat skema uji: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+skema+" CASCADE")
	})

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("membaca TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = skema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("koneksi skema uji: %v", err)
	}
	t.Cleanup(pool.Close)

	for _, nama := range migrasi {
		sql, err := os.ReadFile(filepath.Join("..", "..", "migrations", nama))
		if err != nil {
			t.Fatalf("membaca migrasi %s: %v", nama, err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("menjalankan migrasi %s: %v", nama, err)
		}
	}
	return pool
}

func mongoUji(t *testing.T) *mongo.Database {
	t.Helper()
	uri := os.Getenv("TEST_MONGO_URI")
	if uri == "" {
		t.Skip("TEST_MONGO_URI kosong, integration test MongoDB dilewati")
	}
	ctx := konteks(t)

	client, err := mongo.Connect(options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatalf("koneksi mongo: %v", err)
	}
	if err := client.Ping(ctx, nil); err != nil {
		t.Fatalf("ping mongo: %v", err)
	}

	db := client.Database(namaUnik("antriin_uji"))
	t.Cleanup(func() {
		_ = db.Drop(context.Background())
		_ = client.Disconnect(context.Background())
	})
	return db
}
