package main

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/example/finance-apm-demo/services/internal/telemetry"
	_ "github.com/lib/pq"
)

// UsersGateway owns PostgreSQL access for the Users domain.
type UsersGateway struct {
	db  *sql.DB
	tel *telemetry.Service
}

// OpenUsersGateway opens the dedicated Users database and waits for it to accept connections.
func OpenUsersGateway(ctx context.Context, url string, tel *telemetry.Service) (*UsersGateway, error) {
	db, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	for attempt := 0; attempt < 30; attempt++ {
		if err := db.PingContext(ctx); err == nil {
			return &UsersGateway{db: db, tel: tel}, nil
		}
		select {
		case <-ctx.Done():
			_ = db.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	_ = db.Close()
	return nil, errors.New("users database did not become available")
}

// Close releases the service's database connections.
func (g *UsersGateway) Close() error { return g.db.Close() }

// Ping verifies that the Users database is reachable.
func (g *UsersGateway) Ping(ctx context.Context) error { return g.db.PingContext(ctx) }

// List retrieves all users in creation order.
func (g *UsersGateway) List(ctx context.Context) ([]User, error) {
	ctx, span := g.tel.StartDatabaseSpan(ctx, "users", "SELECT users")
	defer span.End()
	rows, err := g.db.QueryContext(ctx, `SELECT id, email, display_name, tier, created_at FROM users ORDER BY created_at`)
	if err != nil {
		g.tel.Fail(ctx, span, "query users database failed", err)
		return nil, err
	}
	defer rows.Close()
	results := make([]User, 0)
	for rows.Next() {
		result, err := mapUser(rows)
		if err != nil {
			g.tel.Fail(ctx, span, "map user database row failed", err)
			return nil, err
		}
		results = append(results, result)
	}
	if err := rows.Err(); err != nil {
		g.tel.Fail(ctx, span, "iterate user database rows failed", err)
		return nil, err
	}
	return results, nil
}

// Get retrieves one user by its stable UUID.
func (g *UsersGateway) Get(ctx context.Context, id string) (User, error) {
	ctx, span := g.tel.StartDatabaseSpan(ctx, "users", "SELECT user")
	defer span.End()
	result, err := mapUser(g.db.QueryRowContext(ctx, `SELECT id, email, display_name, tier, created_at FROM users WHERE id = $1`, id))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		g.tel.Fail(ctx, span, "query user database failed", err)
	}
	return result, err
}

// Create persists a validated User and returns its creation timestamp.
func (g *UsersGateway) Create(ctx context.Context, result *User) error {
	ctx, span := g.tel.StartDatabaseSpan(ctx, "users", "INSERT user")
	defer span.End()
	err := g.db.QueryRowContext(ctx, `
INSERT INTO users (id, email, display_name, tier)
VALUES ($1, $2, $3, $4)
RETURNING created_at`, result.ID, result.Email, result.DisplayName, result.Tier).Scan(&result.CreatedAt)
	if err != nil {
		g.tel.Fail(ctx, span, "insert user database row failed", err)
	}
	return err
}
