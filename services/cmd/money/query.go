package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var queryMoneyPattern = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]{1,2})?|\.[0-9]{1,2})$`)
var queryCurrencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

type transactionQueryInput struct {
	Currency  string `json:"currency"`
	From      string `json:"from"`
	To        string `json:"to"`
	Page      int    `json:"page"`
	PageSize  int    `json:"page_size"`
	Sort      string `json:"sort"`
	Direction string `json:"direction"`
	Search    string `json:"search"`
	Category  string `json:"category"`
	Payee     string `json:"payee"`
	Kind      string `json:"kind"`
	MinAmount string `json:"min_amount"`
	MaxAmount string `json:"max_amount"`
}

type queryMoneyResponse struct {
	Items    []transaction `json:"items"`
	Page     int           `json:"page"`
	PageSize int           `json:"page_size"`
	Total    int64         `json:"total"`
	Subtotal string        `json:"subtotal"`

	TotalIncome        string               `json:"total_income"`
	TotalExpenses      string               `json:"total_expenses"`
	OpeningBalance     string               `json:"opening_balance"`
	Points             []queryMoneyPoint    `json:"points"`
	Currencies         []string             `json:"currencies"`
	Categories         []string             `json:"categories"`
	ExpensesByCategory []queryMoneyCategory `json:"expenses_by_category"`
	PeriodCount        int64                `json:"period_count"`
	IncomeCount        int64                `json:"income_count"`
	ExpenseCount       int64                `json:"expense_count"`
}
type queryMoneyPoint struct {
	Date    string `json:"date"`
	Balance string `json:"balance"`
}
type queryMoneyCategory struct {
	Category string `json:"category"`
	Amount   string `json:"amount"`
}

func (a *application) queryTransactions(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "money.transactions.query")
	defer span.End()
	if len(r.Header.Values("X-Demo-User-ID")) != 1 {
		a.queryError(ctx, span, w, http.StatusBadRequest, "invalid_actor", "a demo user is required")
		return
	}
	userID, err := uuid.Parse(r.Header.Get("X-Demo-User-ID"))
	if err != nil {
		a.queryError(ctx, span, w, http.StatusBadRequest, "invalid_actor", "a valid demo user is required")
		return
	}
	var input transactionQueryInput
	if err := httpx.Decode(r, &input); err != nil {
		a.queryError(ctx, span, w, http.StatusBadRequest, "invalid_request", "invalid transaction query")
		return
	}
	if err := normalizeTransactionQuery(&input); err != nil {
		a.queryError(ctx, span, w, http.StatusBadRequest, "invalid_filter", "invalid transaction filters")
		return
	}
	result, err := a.runTransactionQuery(ctx, userID.String(), input)
	if err != nil {
		a.tel.OperationError(ctx, "transactions.query", "database_error")
		httpx.Error(w, http.StatusInternalServerError, "could not query transactions")
		return
	}
	httpx.JSON(w, http.StatusOK, result)
}

func (a *application) queryError(ctx context.Context, span trace.Span, w http.ResponseWriter, status int, reason, message string) {
	// The caller controls reason from a fixed allowlist. Request data never becomes
	// a span attribute or log field.
	span.SetStatus(codes.Error, "transaction query rejected")
	a.tel.OperationError(ctx, "transactions.query", reason)
	httpx.Error(w, status, message)
}

func normalizeTransactionQuery(input *transactionQueryInput) error {
	input.Currency = strings.ToUpper(strings.TrimSpace(input.Currency))
	if input.Currency == "" {
		input.Currency = "USD"
	}
	if !queryCurrencyPattern.MatchString(input.Currency) {
		return errors.New("invalid currency")
	}
	for _, date := range []string{input.From, input.To} {
		if date != "" {
			if _, err := time.Parse(time.DateOnly, date); err != nil || strings.HasPrefix(date, "0000-") {
				return errors.New("invalid date")
			}
		}
	}
	if input.From != "" && input.To != "" && input.From > input.To {
		return errors.New("invalid date range")
	}
	if input.Page < 0 {
		return errors.New("invalid page")
	}
	if input.Page == 0 {
		input.Page = 1
	}
	if input.PageSize == 0 {
		input.PageSize = 10
	}
	if input.PageSize != 5 && input.PageSize != 10 && input.PageSize != 25 && input.PageSize != 50 {
		return errors.New("invalid page size")
	}
	if input.Sort == "" {
		input.Sort = "date"
	}
	if input.Sort != "date" && input.Sort != "description" && input.Sort != "category" && input.Sort != "payee" && input.Sort != "amount" {
		return errors.New("invalid sort")
	}
	if input.Direction == "" {
		input.Direction = "desc"
	}
	input.Direction = strings.ToLower(input.Direction)
	if input.Direction != "asc" && input.Direction != "desc" {
		return errors.New("invalid direction")
	}
	if input.Kind != "" && input.Kind != "income" && input.Kind != "expense" {
		return errors.New("invalid kind")
	}
	for _, amount := range []string{input.MinAmount, input.MaxAmount} {
		if amount != "" {
			if len(amount) > 15 || !queryMoneyPattern.MatchString(amount) {
				return errors.New("invalid amount")
			}
			if _, err := strconv.ParseFloat(amount, 64); err != nil {
				return errors.New("invalid amount")
			}
		}
	}
	if input.MinAmount != "" && input.MaxAmount != "" {
		min, _ := strconv.ParseFloat(input.MinAmount, 64)
		max, _ := strconv.ParseFloat(input.MaxAmount, 64)
		if min > max {
			return errors.New("invalid amount range")
		}
	}
	return nil
}

func (a *application) runTransactionQuery(ctx context.Context, user string, input transactionQueryInput) (queryMoneyResponse, error) {
	ctx, span := a.dbSpan(ctx, "query private transactions")
	defer span.End()
	tx, err := a.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return queryMoneyResponse{}, err
	}
	defer tx.Rollback()
	where := `user_id=$1 AND currency=$2 AND (NULLIF($3,'') IS NULL OR transaction_date >= NULLIF($3,'')::date) AND (NULLIF($4,'') IS NULL OR transaction_date <= NULLIF($4,'')::date)`
	base := []any{user, input.Currency, input.From, input.To}
	result := queryMoneyResponse{Page: input.Page, PageSize: input.PageSize, Items: []transaction{}, Points: []queryMoneyPoint{}, Currencies: []string{}, Categories: []string{}, ExpensesByCategory: []queryMoneyCategory{}}
	filter := where + `
    AND ($5='' OR strpos(lower(description),lower($5))>0 OR strpos(lower(payee),lower($5))>0)
    AND ($6='' OR category=$6)
    AND ($7='' OR strpos(lower(payee),lower($7))>0)
    AND ($8='' OR ($8='income' AND amount>0) OR ($8='expense' AND amount<0))
    AND ($9='' OR abs(amount)>=NULLIF($9,'')::numeric)
    AND ($10='' OR abs(amount)<=NULLIF($10,'')::numeric)`
	filters := append(append([]any{}, base...), input.Search, input.Category, input.Payee, input.Kind, input.MinAmount, input.MaxAmount)
	if err = tx.QueryRowContext(ctx, `SELECT count(*),
COALESCE(sum(amount) FILTER (WHERE amount>0),0)::text,
COALESCE(-sum(amount) FILTER (WHERE amount<0),0)::text,
count(*) FILTER (WHERE amount>0),count(*) FILTER (WHERE amount<0)
FROM transactions WHERE `+where, base...).Scan(&result.PeriodCount, &result.TotalIncome, &result.TotalExpenses, &result.IncomeCount, &result.ExpenseCount); err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}

	if err = tx.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(amount),0)::text FROM transactions WHERE `+filter, filters...).Scan(&result.Total, &result.Subtotal); err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	if pages := (result.Total + int64(input.PageSize) - 1) / int64(input.PageSize); pages == 0 {
		result.Page = 1
	} else if int64(result.Page) > pages {
		result.Page = int(pages)
	}
	sorts := map[string]string{"date": "transaction_date", "description": "description", "category": "category", "payee": "payee", "amount": "transactions.amount"}
	order := sorts[input.Sort] + " " + strings.ToUpper(input.Direction)
	query := fmt.Sprintf(`SELECT id,user_id,description,payee,amount::text,currency,category,transaction_date::text,created_at,updated_at FROM transactions WHERE %s ORDER BY %s,created_at %s,id %s LIMIT $11 OFFSET $12`, filter, order, strings.ToUpper(input.Direction), strings.ToUpper(input.Direction))
	args := append(append([]any{}, filters...), input.PageSize, (result.Page-1)*input.PageSize)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		item, scanErr := scanTransaction(rows)
		if scanErr != nil {
			span.SetStatus(codes.Error, "database_error")
			return result, scanErr
		}
		result.Items = append(result.Items, item)
	}
	if err = rows.Err(); err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	rows.Close()
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(amount),0)::text FROM transactions WHERE user_id=$1 AND currency=$2 AND transaction_date<NULLIF($3,'')::date`, user, input.Currency, input.From).Scan(&result.OpeningBalance)
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	pointRows, err := tx.QueryContext(ctx, `WITH daily AS (SELECT transaction_date, SUM(amount) AS delta FROM transactions WHERE `+where+` GROUP BY transaction_date) SELECT transaction_date::text,(SUM(delta) OVER (ORDER BY transaction_date)+$5::numeric)::text FROM daily ORDER BY transaction_date`, append(base, result.OpeningBalance)...)
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	for pointRows.Next() {
		var date, balance string
		if err = pointRows.Scan(&date, &balance); err != nil {
			pointRows.Close()
			span.SetStatus(codes.Error, "database_error")
			return result, err
		}
		result.Points = append(result.Points, queryMoneyPoint{Date: date, Balance: balance})
	}
	if err = pointRows.Err(); err != nil {
		span.SetStatus(codes.Error, "database_error")
		pointRows.Close()
		return result, err
	}
	pointRows.Close()
	currencyRows, err := tx.QueryContext(ctx, `SELECT DISTINCT currency FROM transactions WHERE user_id=$1 ORDER BY currency`, user)
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	for currencyRows.Next() {
		var currency string
		if err = currencyRows.Scan(&currency); err != nil {
			currencyRows.Close()
			return result, err
		}
		result.Currencies = append(result.Currencies, strings.TrimSpace(currency))
	}
	if err = currencyRows.Err(); err != nil {
		currencyRows.Close()
		return result, err
	}
	currencyRows.Close()
	categoryOptions, err := tx.QueryContext(ctx, `SELECT DISTINCT category FROM transactions WHERE user_id=$1 AND currency=$2 ORDER BY category`, user, input.Currency)
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	for categoryOptions.Next() {
		var category string
		if err = categoryOptions.Scan(&category); err != nil {
			categoryOptions.Close()
			return result, err
		}
		result.Categories = append(result.Categories, category)
	}
	if err = categoryOptions.Err(); err != nil {
		categoryOptions.Close()
		return result, err
	}
	categoryOptions.Close()
	categoryRows, err := tx.QueryContext(ctx, `SELECT category,(-sum(amount))::text FROM transactions WHERE `+where+` AND amount<0 GROUP BY category ORDER BY category`, base...)
	if err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	for categoryRows.Next() {
		var item queryMoneyCategory
		if err = categoryRows.Scan(&item.Category, &item.Amount); err != nil {
			categoryRows.Close()
			return result, err
		}
		result.ExpensesByCategory = append(result.ExpensesByCategory, item)
	}
	if err = categoryRows.Err(); err != nil {
		categoryRows.Close()
		return result, err
	}
	categoryRows.Close()
	if err = tx.Commit(); err != nil {
		span.SetStatus(codes.Error, "database_error")
		return result, err
	}
	return result, nil
}
