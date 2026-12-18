package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// The outbox is populated in the same PostgreSQL transaction as each change.
// One row per ID coalesces changes while Elasticsearch is unavailable.
func (a *application) installAnalyticsOutbox(ctx context.Context) error {
	_, err := a.db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS analytics_outbox (transaction_id uuid PRIMARY KEY);
CREATE OR REPLACE FUNCTION queue_transaction_analytics() RETURNS trigger AS $$
BEGIN
  INSERT INTO analytics_outbox(transaction_id) VALUES (COALESCE(NEW.id, OLD.id))
  ON CONFLICT (transaction_id) DO UPDATE SET transaction_id = EXCLUDED.transaction_id;
  RETURN COALESCE(NEW, OLD);
END; $$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS transaction_analytics_outbox ON transactions;
CREATE TRIGGER transaction_analytics_outbox AFTER INSERT OR UPDATE OR DELETE ON transactions
FOR EACH ROW EXECUTE FUNCTION queue_transaction_analytics();
INSERT INTO analytics_outbox(transaction_id) SELECT id FROM transactions ON CONFLICT DO NOTHING;`)
	return err
}

// analyticsDocument is the explicit denormalized search contract. Add fields
// and enrich buildAnalyticsDocument from related SQL entities as they arrive.
type analyticsDocument struct {
	TransactionID   string      `json:"transaction_id"`
	UserID          string      `json:"user_id"`
	Title           string      `json:"title"`
	Payee           string      `json:"payee"`
	Quantity        json.Number `json:"quantity"`
	Currency        string      `json:"currency"`
	Category        string      `json:"category"`
	TransactionDate string      `json:"transaction_date"`
	CreatedAt       time.Time   `json:"created_at"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

func buildAnalyticsDocument(t transaction) analyticsDocument {
	return analyticsDocument{t.ID, t.UserID, t.Description, t.Payee, json.Number(t.Amount), t.Currency, t.Category, t.TransactionDate, t.CreatedAt, t.UpdatedAt}
}

const analyticsMapping = `{"settings":{"number_of_shards":2,"number_of_replicas":2},"mappings":{"dynamic":"strict","properties":{"transaction_id":{"type":"keyword"},"user_id":{"type":"keyword"},"title":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}},"payee":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}},"quantity":{"type":"scaled_float","scaling_factor":100},"currency":{"type":"keyword"},"category":{"type":"keyword"},"transaction_date":{"type":"date"},"created_at":{"type":"date"},"updated_at":{"type":"date"}}}}`

func (a *application) runAnalyticsPublisher(ctx context.Context, endpoint, index string) {
	client := a.tel.ElasticsearchClient()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	mappingReady := false
	for {
		if err := a.publishAnalytics(ctx, client, strings.TrimRight(endpoint, "/"), index, &mappingReady); err != nil && ctx.Err() == nil {
			a.tel.Log(ctx, slog.LevelError, "analytics publishing failed; will retry", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func elasticRequest(ctx context.Context, client *http.Client, method, endpoint string, body []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey := os.Getenv("ELASTICSEARCH_API_KEY"); apiKey != "" {
		if req.URL.Scheme != "https" {
			return 0, nil, fmt.Errorf("Elasticsearch API key requires an HTTPS endpoint")
		}
		req.Header.Set("Authorization", "ApiKey "+apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	return resp.StatusCode, data, err
}

func (a *application) publishAnalytics(ctx context.Context, client *http.Client, endpoint, index string, mappingReady *bool) error {
	ctx, span := a.tel.StartSpan(ctx, "analytics.publish")
	defer span.End()
	indexURL := endpoint + "/" + url.PathEscape(index)
	status, body, err := elasticRequest(ctx, client, http.MethodHead, indexURL, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		*mappingReady = false
		indexConfig := []byte(analyticsMapping)
		if os.Getenv("ANALYTICS_SERVERLESS") == "true" {
			var config map[string]json.RawMessage
			if err := json.Unmarshal(indexConfig, &config); err != nil {
				return fmt.Errorf("parse analytics mapping: %w", err)
			}
			delete(config, "settings")
			indexConfig, err = json.Marshal(config)
			if err != nil {
				return fmt.Errorf("encode analytics mapping: %w", err)
			}
		}
		status, body, err = elasticRequest(ctx, client, http.MethodPut, indexURL, indexConfig)
		if err != nil {
			return err
		}
		if status >= 300 && !(status == 400 && strings.Contains(string(body), "resource_already_exists_exception")) {
			return fmt.Errorf("create analytics index: HTTP %d: %s", status, body)
		}
	} else if status != http.StatusOK {
		return fmt.Errorf("check analytics index: HTTP %d", status)
	}
	// Existing strict-mapped indexes must be upgraded before any documents with payee are sent.
	if !*mappingReady {
		status, body, err = elasticRequest(ctx, client, http.MethodPut, indexURL+"/_mapping", []byte(`{"properties":{"payee":{"type":"text","fields":{"keyword":{"type":"keyword","ignore_above":256}}}}}`))
		if err != nil {
			return err
		}
		if status >= 300 {
			return fmt.Errorf("update analytics mapping: HTTP %d: %s", status, body)
		}
		*mappingReady = true
	}
	for i := 0; i < 100; i++ {
		processed, err := a.publishNext(ctx, client, indexURL)
		if err != nil {
			a.tel.Fail(ctx, span, "publish analytics document", err)
			return err
		}
		if !processed {
			break
		}
	}
	return nil
}

// Locking the outbox row across the HTTP write serializes updates and prevents
// an older projection from overwriting a newer one, including with multiple workers.
func (a *application) publishNext(ctx context.Context, client *http.Client, indexURL string) (bool, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT transaction_id FROM analytics_outbox ORDER BY transaction_id FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var t transaction
	err = tx.QueryRowContext(ctx, `SELECT id,user_id,description,payee,amount::text,currency,category,transaction_date::text,created_at,updated_at FROM transactions WHERE id=$1`, id).Scan(&t.ID, &t.UserID, &t.Description, &t.Payee, &t.Amount, &t.Currency, &t.Category, &t.TransactionDate, &t.CreatedAt, &t.UpdatedAt)
	method := http.MethodPut
	var body []byte
	if err == sql.ErrNoRows {
		method = http.MethodDelete
	} else if err != nil {
		return false, err
	} else if body, err = json.Marshal(buildAnalyticsDocument(t)); err != nil {
		return false, err
	}
	status, response, err := elasticRequest(ctx, client, method, indexURL+"/_doc/"+url.PathEscape(id), body)
	if err != nil {
		return false, err
	}
	if status >= 300 && !(method == http.MethodDelete && status == http.StatusNotFound) {
		return false, fmt.Errorf("index document: HTTP %d: %s", status, response)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM analytics_outbox WHERE transaction_id=$1`, id); err != nil {
		return false, err
	}
	return true, tx.Commit()
}
