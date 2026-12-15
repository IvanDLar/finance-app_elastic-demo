package main

import "time"

// User is the Users domain entity returned by the service API.
type User struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Tier        string    `json:"tier"`
	CreatedAt   time.Time `json:"created_at"`
}

// CreateUserInput is the caller-supplied data needed to create a User.
type CreateUserInput struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Tier        string `json:"tier"`
}
