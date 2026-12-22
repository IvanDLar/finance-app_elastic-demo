package main

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// MoneyController owns transaction validation and coordinates the persistence gateway.
type MoneyController struct{ gateway *application }

// NewMoneyController creates the Money use-case layer.
func NewMoneyController(gateway *application) *MoneyController {
	return &MoneyController{gateway: gateway}
}

// Health verifies access to the Money database.
func (c *MoneyController) Health(ctx context.Context) error { return c.gateway.db.PingContext(ctx) }

// List validates ownership and returns the owner's transactions.
func (c *MoneyController) List(ctx context.Context, userID string) ([]transaction, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return nil, ErrInvalidUserID
	}
	return c.gateway.findTransactions(ctx, userID)
}

// Get validates an ID and returns a single transaction.
func (c *MoneyController) Get(ctx context.Context, id string, owner uuid.NullUUID) (transaction, error) {
	if _, err := uuid.Parse(id); err != nil {
		return transaction{}, ErrInvalidTransactionID
	}
	return c.gateway.lookupTransaction(ctx, id, owner)
}

// Create validates input and persists a new transaction entity.
func (c *MoneyController) Create(ctx context.Context, input transactionInput) (transaction, error) {
	if err := validateTransaction(&input); err != nil {
		return transaction{}, err
	}
	result := transaction{ID: uuid.NewString(), UserID: input.UserID, Description: input.Description, Payee: payeeValue(input.Payee), Amount: input.Amount, Currency: input.Currency, Category: input.Category, TransactionDate: input.TransactionDate}
	return result, c.gateway.insertTransaction(ctx, &result)
}

func payeeValue(payee *string) string {
	if payee == nil {
		return ""
	}
	return *payee
}

// Update validates input and replaces an existing transaction.
func (c *MoneyController) Update(ctx context.Context, id string, input transactionInput, owner uuid.NullUUID) (transaction, error) {
	if _, err := uuid.Parse(id); err != nil {
		return transaction{}, ErrInvalidTransactionID
	}
	if err := validateTransaction(&input); err != nil {
		return transaction{}, err
	}
	return c.gateway.replaceTransaction(ctx, id, input, owner)
}

// Delete validates an ID and removes the corresponding transaction.
func (c *MoneyController) Delete(ctx context.Context, id string, owner uuid.NullUUID) error {
	if _, err := uuid.Parse(id); err != nil {
		return ErrInvalidTransactionID
	}
	ctx, span := c.gateway.dbSpan(ctx, "DELETE transaction")
	defer span.End()
	result, err := c.gateway.db.ExecContext(ctx, `DELETE FROM transactions WHERE id = $1 AND ($2::uuid IS NULL OR user_id = $2)`, id, owner)
	if err != nil {
		c.gateway.tel.Fail(ctx, span, "delete transaction database row failed", err)
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// validateTransaction applies the Money domain defaults and input constraints.
func validateTransaction(input *transactionInput) error {
	if _, err := uuid.Parse(input.UserID); err != nil {
		return ErrInvalidUserID
	}
	if strings.TrimSpace(input.Description) == "" || strings.TrimSpace(input.Amount) == "" {
		return ErrInvalidTransaction
	}
	if amount, err := strconv.ParseFloat(input.Amount, 64); err != nil || amount == 0 {
		return ErrInvalidAmount
	}
	if input.Currency == "" {
		input.Currency = "USD"
	}
	input.Currency = strings.ToUpper(input.Currency)
	if len(input.Currency) != 3 {
		return ErrInvalidCurrency
	}
	if input.Category == "" {
		input.Category = "general"
	}
	if input.TransactionDate == "" {
		input.TransactionDate = time.Now().Format(time.DateOnly)
	}
	if _, err := time.Parse(time.DateOnly, input.TransactionDate); err != nil {
		return ErrInvalidDate
	}
	return nil
}

var (
	ErrInvalidUserID        = errors.New("user_id must be a UUID")
	ErrInvalidTransactionID = errors.New("id must be a UUID")
	ErrInvalidTransaction   = errors.New("description and amount are required")
	ErrInvalidAmount        = errors.New("amount must be a non-zero decimal")
	ErrInvalidCurrency      = errors.New("currency must be a three-letter code")
	ErrInvalidDate          = errors.New("transaction_date must be YYYY-MM-DD")
)
