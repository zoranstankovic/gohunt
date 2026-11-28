//go:build integration

package db_test

import (
	"context"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/zoranstankovic/gohunt/internal/db"
	"github.com/zoranstankovic/gohunt/internal/db/sqlc"
)

func TestPoolMigrateAndQuery_Integration(t *testing.T) {
	ctx := context.Background()

	pgContainer, err := postgres.Run(ctx,
		"postgres:17-alpine",
		postgres.WithDatabase("gohunt_test"),
		postgres.WithUsername("gohunt"),
		postgres.WithPassword("gohunt"),
		postgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, pgContainer)
	if err != nil {
		t.Fatalf("failed to start postgres container: %v", err)
	}

	connStr, err := pgContainer.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("failed to get connection string: %v", err)
	}

	pool, err := db.NewPool(ctx, connStr)
	if err != nil {
		t.Fatalf("db.NewPool failed: %v", err)
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("db.MigrateUp failed: %v", err)
	}

	queries := sqlc.New(pool)
	ok, err := queries.Ping(ctx)
	if err != nil {
		t.Fatalf("queries.Ping failed: %v", err)
	}
	if ok != 1 {
		t.Errorf("expected Ping to return 1, got %d", ok)
	}
}
