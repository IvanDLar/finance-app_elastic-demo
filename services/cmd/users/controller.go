package main

import (
	"context"
	"strings"

	"github.com/google/uuid"
)

// UsersController applies Users domain validation and delegates persistence to the gateway.
type UsersController struct{ gateway *UsersGateway }

// NewUsersController creates the Users use-case layer.
func NewUsersController(gateway *UsersGateway) *UsersController {
	return &UsersController{gateway: gateway}
}

// Health reports whether the domain's backing store is reachable.
func (c *UsersController) Health(ctx context.Context) error { return c.gateway.Ping(ctx) }

// List returns every User available to the caller.
func (c *UsersController) List(ctx context.Context) ([]User, error) { return c.gateway.List(ctx) }

// Get validates a user ID and returns its matching User.
func (c *UsersController) Get(ctx context.Context, id string) (User, error) {
	if _, err := uuid.Parse(id); err != nil {
		return User{}, ErrInvalidID
	}
	return c.gateway.Get(ctx, id)
}

// Create validates input, supplies domain defaults, and persists a new User.
func (c *UsersController) Create(ctx context.Context, input CreateUserInput) (User, error) {
	if strings.TrimSpace(input.Email) == "" || strings.TrimSpace(input.DisplayName) == "" {
		return User{}, ErrInvalidUser
	}
	if input.Tier == "" {
		input.Tier = "standard"
	}
	result := User{ID: uuid.NewString(), Email: input.Email, DisplayName: input.DisplayName, Tier: input.Tier}
	if err := c.gateway.Create(ctx, &result); err != nil {
		return User{}, err
	}
	return result, nil
}
