package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
)

type sharedTransactionFields struct {
	Description     string  `json:"description"`
	Payee           *string `json:"payee,omitempty"`
	Amount          string  `json:"amount"`
	Currency        string  `json:"currency"`
	Category        string  `json:"category"`
	TransactionDate string  `json:"transaction_date"`
}

type sharedTransactionInput struct {
	sharedTransactionFields
	RequestID string `json:"request_id"`
}

type sharedTransactionPatch struct {
	sharedTransactionFields
}

type sharedCommentInput struct {
	Body      string `json:"body"`
	RequestID string `json:"request_id"`
}

type sharedComment struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type validatedSharedTransaction struct {
	Description     string
	Payee           string
	Amount          string
	Currency        string
	Category        string
	TransactionDate string
}

var (
	amountPattern   = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]{1,2})?|\.[0-9]{1,2})$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

func validateSharedTransaction(input *sharedTransactionFields, userID string) (validatedSharedTransaction, error) {
	amount := input.Amount
	result := validatedSharedTransaction{Description: strings.TrimSpace(input.Description), Payee: payeeValue(input.Payee), Amount: amount, Currency: strings.ToUpper(strings.TrimSpace(input.Currency)), Category: strings.TrimSpace(input.Category), TransactionDate: strings.TrimSpace(input.TransactionDate)}
	if result.Description == "" || !amountPattern.MatchString(amount) {
		return result, errSharedBad
	}
	magnitude := strings.TrimPrefix(strings.TrimPrefix(amount, "+"), "-")
	whole, fraction, _ := strings.Cut(magnitude, ".")
	whole = strings.TrimLeft(whole, "0")
	if len(whole) > 12 || strings.Trim(magnitude, "0.") == "" {
		return result, errSharedBad
	}
	// Normalize equivalent amounts to the same retry fingerprint.
	if whole == "" {
		whole = "0"
	}
	result.Amount = whole + "." + (fraction + "00")[:2]
	if strings.HasPrefix(amount, "-") {
		result.Amount = "-" + result.Amount
	}
	if result.Currency == "" {
		result.Currency = "USD"
	}
	if !currencyPattern.MatchString(result.Currency) {
		return result, errSharedBad
	}
	if result.Category == "" {
		result.Category = "general"
	}
	if result.TransactionDate == "" {
		result.TransactionDate = time.Now().Format(time.DateOnly)
	}
	privateInput := transactionInput{UserID: userID, Description: result.Description, Payee: &result.Payee, Amount: result.Amount, Currency: result.Currency, Category: result.Category, TransactionDate: result.TransactionDate}
	if err := validateTransaction(&privateInput); err != nil {
		return result, errSharedBad
	}
	result.Description = privateInput.Description
	result.Currency = privateInput.Currency
	result.Category = privateInput.Category
	result.TransactionDate = privateInput.TransactionDate
	return result, nil
}

func sharedTransactionPayloadHash(spaceID, requestDate string, value validatedSharedTransaction) string {
	// Hash the requested date, not the generated default, so a retry across
	// midnight still describes the same create attempt.
	value.TransactionDate = strings.TrimSpace(requestDate)
	payload := struct {
		SpaceID string `json:"space_id"`
		validatedSharedTransaction
	}{SpaceID: spaceID, validatedSharedTransaction: value}
	encoded, _ := json.Marshal(payload)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func sharedCommentPayloadHash(spaceID, transactionID, body string) string {
	encoded, _ := json.Marshal(struct {
		SpaceID       string `json:"space_id"`
		TransactionID string `json:"transaction_id"`
		Body          string `json:"body"`
	}{spaceID, transactionID, body})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

const sharedTransactionColumns = `t.id,t.user_id,t.description,t.payee,t.amount::text,t.currency,t.category,t.transaction_date::text,t.created_at,t.updated_at`

func (h *MoneyHandler) listSharedTransactions(w http.ResponseWriter, r *http.Request) {
	user, spaceID, ok := sharedRouteIDs(w, r)
	if !ok {
		return
	}
	var accessible bool
	err := h.controller.gateway.db.QueryRowContext(r.Context(), `SELECT EXISTS(
SELECT 1 FROM shared_spaces WHERE id=$1 AND (owner_id=$2 OR member_id=$2))`, spaceID, user).Scan(&accessible)
	if err != nil {
		sharedFail(w, err)
		return
	}
	if !accessible {
		sharedFail(w, sql.ErrNoRows)
		return
	}
	rows, err := h.controller.gateway.db.QueryContext(r.Context(), `SELECT `+sharedTransactionColumns+`
FROM shared_transactions t JOIN shared_spaces s ON s.id=t.space_id
WHERE s.id=$1 AND (s.owner_id=$2 OR s.member_id=$2)
ORDER BY t.transaction_date DESC,t.created_at DESC,t.id`, spaceID, user)
	if err != nil {
		sharedFail(w, err)
		return
	}
	defer rows.Close()
	items := []transaction{}
	for rows.Next() {
		item, scanErr := scanTransaction(rows)
		if scanErr != nil {
			sharedFail(w, scanErr)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		sharedFail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, items)
}

func (h *MoneyHandler) createSharedTransaction(w http.ResponseWriter, r *http.Request) {
	user, spaceID, ok := sharedRouteIDs(w, r)
	if !ok {
		return
	}
	var input sharedTransactionInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	requestID, err := uuid.Parse(input.RequestID)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "request_id must be a UUID")
		return
	}
	value, err := validateSharedTransaction(&input.sharedTransactionFields, user)
	if err != nil {
		sharedFail(w, err)
		return
	}
	payloadHash := sharedTransactionPayloadHash(spaceID, input.TransactionDate, value)
	tx, err := h.controller.gateway.db.BeginTx(r.Context(), nil)
	if err != nil {
		sharedFail(w, err)
		return
	}
	defer tx.Rollback()
	if err = lockRequestKey(r.Context(), tx, user, requestID); err != nil {
		sharedFail(w, err)
		return
	}
	if _, _, err = lockSharedSpace(r.Context(), tx, user, spaceID); err != nil {
		sharedFail(w, err)
		return
	}
	var operation, oldHash string
	var resourceID string
	err = tx.QueryRowContext(r.Context(), `SELECT operation,payload_hash,resource_id FROM shared_request_keys WHERE actor_id=$1 AND request_id=$2`, user, requestID).Scan(&operation, &oldHash, &resourceID)
	if err == nil {
		if operation != "shared_transaction" || oldHash != payloadHash {
			sharedFail(w, errSharedConflict)
			return
		}
		replay, loadErr := loadSharedTransactionByResource(r.Context(), tx, user, spaceID, resourceID)
		if loadErr != nil {
			sharedFail(w, loadErr)
			return
		}
		if err = tx.Commit(); err != nil {
			sharedFail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, replay)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		sharedFail(w, err)
		return
	}
	item := transaction{ID: uuid.NewString(), UserID: user, Description: value.Description, Payee: value.Payee, Amount: value.Amount, Currency: value.Currency, Category: value.Category, TransactionDate: value.TransactionDate}
	err = tx.QueryRowContext(r.Context(), `INSERT INTO shared_transactions(id,space_id,user_id,description,payee,amount,currency,category,transaction_date)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)
RETURNING created_at,updated_at`, item.ID, spaceID, user, item.Description, item.Payee, item.Amount, item.Currency, item.Category, item.TransactionDate).Scan(&item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		sharedFail(w, err)
		return
	}
	if _, err = tx.ExecContext(r.Context(), `INSERT INTO shared_request_keys(actor_id,request_id,operation,resource_id,payload_hash)
VALUES($1,$2,'shared_transaction',$3,$4)`, user, requestID, item.ID, payloadHash); err != nil {
		sharedFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		sharedFail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, item)
}

func (h *MoneyHandler) getSharedTransaction(w http.ResponseWriter, r *http.Request) {
	user, spaceID, transactionID, ok := sharedRouteIDsWithTransaction(w, r)
	if !ok {
		return
	}
	item, err := loadSharedTransaction(r.Context(), h.controller.gateway.db, user, spaceID, transactionID)
	if err != nil {
		sharedFail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, item)
}

func (h *MoneyHandler) updateSharedTransaction(w http.ResponseWriter, r *http.Request) {
	user, spaceID, transactionID, ok := sharedRouteIDsWithTransaction(w, r)
	if !ok {
		return
	}
	var input sharedTransactionPatch
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	value, err := validateSharedTransaction(&input.sharedTransactionFields, user)
	if err != nil {
		sharedFail(w, err)
		return
	}
	tx, err := h.controller.gateway.db.BeginTx(r.Context(), nil)
	if err != nil {
		sharedFail(w, err)
		return
	}
	defer tx.Rollback()
	item, err := scanTransaction(tx.QueryRowContext(r.Context(), `SELECT `+sharedTransactionColumns+`
FROM shared_transactions t JOIN shared_spaces s ON s.id=t.space_id
WHERE s.id=$1 AND t.id=$2 AND (s.owner_id=$3 OR s.member_id=$3)
FOR UPDATE OF s,t`, spaceID, transactionID, user))
	if err != nil {
		sharedFail(w, err)
		return
	}
	if item.UserID != user {
		sharedFail(w, errSharedForbidden)
		return
	}
	var payee any
	if input.Payee != nil {
		payee = value.Payee
	}
	err = tx.QueryRowContext(r.Context(), `UPDATE shared_transactions SET description=$3,payee=COALESCE($4,payee),amount=$5,currency=$6,category=$7,transaction_date=$8,updated_at=NOW()
WHERE id=$1 AND space_id=$2
RETURNING id,user_id,description,payee,amount::text,currency,category,transaction_date::text,created_at,updated_at`, transactionID, spaceID, value.Description, payee, value.Amount, value.Currency, value.Category, value.TransactionDate).
		Scan(&item.ID, &item.UserID, &item.Description, &item.Payee, &item.Amount, &item.Currency, &item.Category, &item.TransactionDate, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		sharedFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		sharedFail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, item)
}

func (h *MoneyHandler) deleteSharedTransaction(w http.ResponseWriter, r *http.Request) {
	user, spaceID, transactionID, ok := sharedRouteIDsWithTransaction(w, r)
	if !ok {
		return
	}
	tx, err := h.controller.gateway.db.BeginTx(r.Context(), nil)
	if err != nil {
		sharedFail(w, err)
		return
	}
	defer tx.Rollback()
	item, err := scanTransaction(tx.QueryRowContext(r.Context(), `SELECT `+sharedTransactionColumns+`
FROM shared_transactions t JOIN shared_spaces s ON s.id=t.space_id
WHERE s.id=$1 AND t.id=$2 AND (s.owner_id=$3 OR s.member_id=$3)
FOR UPDATE OF s,t`, spaceID, transactionID, user))
	if err != nil {
		sharedFail(w, err)
		return
	}
	if item.UserID != user {
		sharedFail(w, errSharedForbidden)
		return
	}
	if _, err = tx.ExecContext(r.Context(), `DELETE FROM shared_transactions WHERE id=$1 AND space_id=$2`, transactionID, spaceID); err != nil {
		sharedFail(w, err)
		return
	}
	if err = tx.Commit(); err != nil {
		sharedFail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *MoneyHandler) listSharedComments(w http.ResponseWriter, r *http.Request) {
	user, spaceID, transactionID, ok := sharedRouteIDsWithTransaction(w, r)
	if !ok {
		return
	}
	var accessible bool
	err := h.controller.gateway.db.QueryRowContext(r.Context(), `SELECT EXISTS(
SELECT 1 FROM shared_transactions t JOIN shared_spaces s ON s.id=t.space_id
WHERE t.id=$1 AND s.id=$2 AND (s.owner_id=$3 OR s.member_id=$3))`, transactionID, spaceID, user).Scan(&accessible)
	if err != nil {
		sharedFail(w, err)
		return
	}
	if !accessible {
		sharedFail(w, sql.ErrNoRows)
		return
	}
	rows, err := h.controller.gateway.db.QueryContext(r.Context(), `SELECT id,user_id,body,created_at FROM shared_comments
WHERE space_id=$1 AND transaction_id=$2 ORDER BY created_at,id`, spaceID, transactionID)
	if err != nil {
		sharedFail(w, err)
		return
	}
	defer rows.Close()
	items := []sharedComment{}
	for rows.Next() {
		var item sharedComment
		if err = rows.Scan(&item.ID, &item.UserID, &item.Body, &item.CreatedAt); err != nil {
			sharedFail(w, err)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		sharedFail(w, err)
		return
	}
	httpx.JSON(w, http.StatusOK, items)
}

func (h *MoneyHandler) createSharedComment(w http.ResponseWriter, r *http.Request) {
	user, spaceID, transactionID, ok := sharedRouteIDsWithTransaction(w, r)
	if !ok {
		return
	}
	var input sharedCommentInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body := strings.TrimSpace(input.Body)
	if len([]rune(body)) < 1 || len([]rune(body)) > 2000 {
		httpx.Error(w, http.StatusBadRequest, "body must contain 1 to 2000 characters")
		return
	}
	requestID, err := uuid.Parse(input.RequestID)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "request_id must be a UUID")
		return
	}
	payloadHash := sharedCommentPayloadHash(spaceID, transactionID, body)
	tx, err := h.controller.gateway.db.BeginTx(r.Context(), nil)
	if err != nil {
		sharedFail(w, err)
		return
	}
	defer tx.Rollback()
	if err = lockRequestKey(r.Context(), tx, user, requestID); err != nil {
		sharedFail(w, err)
		return
	}
	ownerID, memberID, err := lockSharedSpace(r.Context(), tx, user, spaceID)
	if err != nil {
		sharedFail(w, err)
		return
	}
	var accessible bool
	err = tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM shared_transactions WHERE id=$1 AND space_id=$2)`, transactionID, spaceID).Scan(&accessible)
	if err != nil {
		sharedFail(w, err)
		return
	}
	if !accessible {
		sharedFail(w, sql.ErrNoRows)
		return
	}
	var operation, oldHash, resourceID string
	err = tx.QueryRowContext(r.Context(), `SELECT operation,payload_hash,resource_id FROM shared_request_keys WHERE actor_id=$1 AND request_id=$2`, user, requestID).Scan(&operation, &oldHash, &resourceID)
	if err == nil {
		if operation != "shared_comment" || oldHash != payloadHash {
			sharedFail(w, errSharedConflict)
			return
		}
		var replay sharedComment
		err = tx.QueryRowContext(r.Context(), `SELECT id,user_id,body,created_at FROM shared_comments
WHERE id=$1 AND space_id=$2 AND transaction_id=$3`, resourceID, spaceID, transactionID).Scan(&replay.ID, &replay.UserID, &replay.Body, &replay.CreatedAt)
		if err != nil {
			sharedFail(w, err)
			return
		}
		if err = tx.Commit(); err != nil {
			sharedFail(w, err)
			return
		}
		httpx.JSON(w, http.StatusOK, replay)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		sharedFail(w, err)
		return
	}
	comment := sharedComment{ID: uuid.NewString(), UserID: user, Body: body}
	err = tx.QueryRowContext(r.Context(), `INSERT INTO shared_comments(id,space_id,transaction_id,user_id,body)
VALUES($1,$2,$3,$4,$5) RETURNING created_at`, comment.ID, spaceID, transactionID, user, body).Scan(&comment.CreatedAt)
	if err != nil {
		sharedFail(w, err)
		return
	}
	if _, err = tx.ExecContext(r.Context(), `INSERT INTO shared_request_keys(actor_id,request_id,operation,resource_id,payload_hash)
VALUES($1,$2,'shared_comment',$3,$4)`, user, requestID, comment.ID, payloadHash); err != nil {
		sharedFail(w, err)
		return
	}
	if memberID.Valid {
		recipient := ownerID
		if user == ownerID {
			recipient = memberID.String
		}
		if recipient != user {
			_, err = tx.ExecContext(r.Context(), `INSERT INTO shared_notifications(id,recipient_id,kind,actor_id,space_id,transaction_id)
VALUES($1,$2,'comment',$3,$4,$5)`, uuid.NewString(), recipient, user, spaceID, transactionID)
			if err != nil {
				sharedFail(w, err)
				return
			}
		}
	}
	if err = tx.Commit(); err != nil {
		sharedFail(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, comment)
}

func sharedRouteIDs(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	user, err := currentUser(r)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "X-Demo-User-ID must be a UUID")
		return "", "", false
	}
	spaceID, err := validPathID(r, "spaceID")
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "spaceID must be a UUID")
		return "", "", false
	}
	return user, spaceID, true
}

func sharedRouteIDsWithTransaction(w http.ResponseWriter, r *http.Request) (string, string, string, bool) {
	user, spaceID, ok := sharedRouteIDs(w, r)
	if !ok {
		return "", "", "", false
	}
	transactionID, err := validPathID(r, "transactionID")
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "transactionID must be a UUID")
		return "", "", "", false
	}
	return user, spaceID, transactionID, true
}

func lockSharedSpace(ctx context.Context, tx *sql.Tx, user, spaceID string) (string, sql.NullString, error) {
	var ownerID string
	var memberID sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT owner_id,member_id FROM shared_spaces
WHERE id=$1 AND (owner_id=$2 OR member_id=$2) FOR UPDATE`, spaceID, user).Scan(&ownerID, &memberID)
	return ownerID, memberID, err
}

func loadSharedTransaction(ctx context.Context, db *sql.DB, user, spaceID, transactionID string) (transaction, error) {
	return scanTransaction(db.QueryRowContext(ctx, `SELECT `+sharedTransactionColumns+`
FROM shared_transactions t JOIN shared_spaces s ON s.id=t.space_id
WHERE s.id=$1 AND t.id=$2 AND (s.owner_id=$3 OR s.member_id=$3)`, spaceID, transactionID, user))
}

func loadSharedTransactionByResource(ctx context.Context, tx *sql.Tx, user, spaceID, transactionID string) (transaction, error) {
	return scanTransaction(tx.QueryRowContext(ctx, `SELECT `+sharedTransactionColumns+`
FROM shared_transactions t JOIN shared_spaces s ON s.id=t.space_id
WHERE s.id=$1 AND t.id=$2 AND (s.owner_id=$3 OR s.member_id=$3)`, spaceID, transactionID, user))
}
