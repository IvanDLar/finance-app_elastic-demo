package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// installSharedMigrations is deliberately safe to run against both an existing
// volume and an empty database. Shared data lives outside the private transaction
// tables, so the analytics outbox continues to publish only private records.

func (a *application) installSharedMigrations(ctx context.Context) error {
	_, err := a.db.ExecContext(ctx, sharedSchema)
	return err
}

const sharedSchema = `
CREATE TABLE IF NOT EXISTS shared_spaces (
 id UUID PRIMARY KEY, name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
 owner_id UUID NOT NULL, member_id UUID NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 CHECK (member_id IS NULL OR member_id <> owner_id)
);
CREATE INDEX IF NOT EXISTS shared_spaces_owner_idx ON shared_spaces(owner_id);
CREATE INDEX IF NOT EXISTS shared_spaces_member_idx ON shared_spaces(member_id);
CREATE TABLE IF NOT EXISTS shared_invitations (
 id UUID PRIMARY KEY, space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
 invitee_id UUID NOT NULL, status TEXT NOT NULL CHECK (status IN ('pending','accepted','declined','canceled')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), resolved_at TIMESTAMPTZ NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS shared_invitations_one_pending_per_space
 ON shared_invitations(space_id) WHERE status='pending';
CREATE TABLE IF NOT EXISTS shared_request_keys (
 actor_id UUID NOT NULL, request_id UUID NOT NULL, operation TEXT NOT NULL,
 resource_id UUID NOT NULL, payload_hash TEXT NOT NULL DEFAULT '',
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 PRIMARY KEY(actor_id, request_id)
);
CREATE TABLE IF NOT EXISTS shared_notifications (
 id UUID PRIMARY KEY, recipient_id UUID NOT NULL,
 kind TEXT NOT NULL CHECK (kind IN ('invitation','comment')),
 actor_id UUID NOT NULL, space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
 invitation_id UUID NULL REFERENCES shared_invitations(id) ON DELETE CASCADE,
 transaction_id UUID NULL, read_at TIMESTAMPTZ NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS shared_notifications_recipient_created_idx
 ON shared_notifications(recipient_id, created_at DESC);
ALTER TABLE shared_request_keys ADD COLUMN IF NOT EXISTS payload_hash TEXT NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS shared_transactions (
 id UUID PRIMARY KEY, space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
 user_id UUID NOT NULL, description TEXT NOT NULL, payee TEXT NOT NULL DEFAULT '',
 amount NUMERIC(14,2) NOT NULL, currency CHAR(3) NOT NULL DEFAULT 'USD',
 category TEXT NOT NULL DEFAULT 'general', transaction_date DATE NOT NULL DEFAULT CURRENT_DATE,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS shared_transactions_space_date_idx
 ON shared_transactions(space_id, transaction_date DESC, created_at DESC);
CREATE TABLE IF NOT EXISTS shared_comments (
 id UUID PRIMARY KEY, space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
 transaction_id UUID NOT NULL REFERENCES shared_transactions(id) ON DELETE CASCADE,
 user_id UUID NOT NULL, body TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS shared_comments_transaction_created_idx
 ON shared_comments(transaction_id, created_at, id);
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='shared_notifications_transaction_fk') THEN
  ALTER TABLE shared_notifications ADD CONSTRAINT shared_notifications_transaction_fk
   FOREIGN KEY (transaction_id) REFERENCES shared_transactions(id) ON DELETE CASCADE;
 END IF;
END $$;
`

const sharedSpaceProjection = `SELECT s.id,s.name,s.owner_id,s.member_id,i.id,i.invitee_id
FROM shared_spaces s
LEFT JOIN shared_invitations i ON i.space_id=s.id AND i.status='pending'`

type sharedSpace struct {
	ID                  string  `json:"id"`
	Name                string  `json:"name"`
	OwnerID             string  `json:"owner_id"`
	MemberID            *string `json:"member_id"`
	PendingInvitationID *string `json:"pending_invitation_id"`
	PendingInviteeID    *string `json:"pending_invitee_id"`
}
type sharedInvitation struct {
	ID        string `json:"id"`
	SpaceID   string `json:"space_id"`
	InviteeID string `json:"invitee_id"`
	Status    string `json:"status"`
}
type sharedNotification struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	ActorID       string  `json:"actor_id"`
	SpaceID       string  `json:"space_id"`
	SpaceName     string  `json:"space_name"`
	InvitationID  *string `json:"invitation_id"`
	TransactionID *string `json:"transaction_id"`
	ReadAt        *string `json:"read_at"`
	CreatedAt     string  `json:"created_at"`
}
type notificationList struct {
	UnreadCount int                  `json:"unread_count"`
	Items       []sharedNotification `json:"items"`
}
type sharedCreateInput struct {
	Name      string `json:"name"`
	RequestID string `json:"request_id"`
}
type invitationCreateInput struct {
	InviteeID string `json:"invitee_id"`
	RequestID string `json:"request_id"`
}

var (
	errSharedBad       = errors.New("invalid shared-space request")
	errSharedForbidden = errors.New("shared-space action forbidden")
	errSharedConflict  = errors.New("shared-space conflict")
)

func (h *MoneyHandler) RegisterShared(mux *http.ServeMux) {
	register := func(pattern string, handler http.HandlerFunc) {
		mux.Handle(pattern, h.tel.HTTP(pattern, handler))
	}
	register("GET /v1/shared-spaces", h.listSharedSpaces)
	register("POST /v1/shared-spaces", h.createSharedSpace)
	register("GET /v1/shared-spaces/{spaceID}", h.getSharedSpace)
	register("POST /v1/shared-spaces/{spaceID}/invitations", h.createInvitation)
	register("GET /v1/shared-spaces/{spaceID}/transactions", h.listSharedTransactions)
	register("POST /v1/shared-spaces/{spaceID}/transactions", h.createSharedTransaction)
	register("GET /v1/shared-spaces/{spaceID}/transactions/{transactionID}", h.getSharedTransaction)
	register("PATCH /v1/shared-spaces/{spaceID}/transactions/{transactionID}", h.updateSharedTransaction)
	register("DELETE /v1/shared-spaces/{spaceID}/transactions/{transactionID}", h.deleteSharedTransaction)
	register("GET /v1/shared-spaces/{spaceID}/transactions/{transactionID}/comments", h.listSharedComments)
	register("POST /v1/shared-spaces/{spaceID}/transactions/{transactionID}/comments", h.createSharedComment)
	register("POST /v1/invitations/{invitationID}/{decision}", h.decideInvitation)
	register("GET /v1/notifications", h.listNotifications)
	register("POST /v1/notifications/{notificationID}/read", h.readNotification)
}

func currentUser(r *http.Request) (string, error) {
	s := r.Header.Get("X-Demo-User-ID")
	id, e := uuid.Parse(s)
	return id.String(), e
}

func validPathID(r *http.Request, key string) (string, error) {
	s := r.PathValue(key)
	id, e := uuid.Parse(s)
	return id.String(), e
}

func lockRequestKey(ctx context.Context, tx *sql.Tx, actor string, request uuid.UUID) error {
	// Serialize retries before checking/inserting the author-specific key.
	var lockResult string
	return tx.QueryRowContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1 || ':' || $2, 0))::text`, actor, request.String()).Scan(&lockResult)
}

func decodeShared[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	if err := httpx.Decode(r, &v); err != nil {
		httpx.Error(w, 400, "invalid JSON payload")
		return v, false
	}
	return v, true
}

func (h *MoneyHandler) listSharedSpaces(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	rows, e := h.controller.gateway.db.QueryContext(r.Context(), sharedSpaceProjection+`
WHERE s.owner_id=$1 OR s.member_id=$1
ORDER BY s.created_at,s.id`, user)
	if e != nil {
		sharedFail(w, e)
		return
	}
	defer rows.Close()
	out := []sharedSpace{}
	for rows.Next() {
		x, err := scanSharedSpace(rows)
		if err != nil {
			e = err
			sharedFail(w, e)
			return
		}
		out = append(out, x)
	}
	if e = rows.Err(); e != nil {
		sharedFail(w, e)
		return
	}
	httpx.JSON(w, 200, out)
}

func (h *MoneyHandler) getSharedSpace(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	id, e := validPathID(r, "spaceID")
	if e != nil {
		httpx.Error(w, 400, "spaceID must be a UUID")
		return
	}
	x, e := scanSharedSpace(h.controller.gateway.db.QueryRowContext(r.Context(), sharedSpaceProjection+`
WHERE s.id=$1 AND (s.owner_id=$2 OR s.member_id=$2)`, id, user))
	if e != nil {
		sharedFail(w, e)
		return
	}
	httpx.JSON(w, 200, x)
}

func scanSharedSpace(row rowScanner) (sharedSpace, error) {
	var x sharedSpace
	var m, p, pi sql.NullString
	err := row.Scan(&x.ID, &x.Name, &x.OwnerID, &m, &p, &pi)
	x.MemberID = nullableString(m)
	x.PendingInvitationID = nullableString(p)
	x.PendingInviteeID = nullableString(pi)
	return x, err
}

func nullableString(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

func (h *MoneyHandler) createSharedSpace(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	in, ok := decodeShared[sharedCreateInput](w, r)
	if !ok {
		return
	}
	request, e := uuid.Parse(in.RequestID)
	if e != nil {
		httpx.Error(w, 400, "request_id must be a UUID")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if len([]rune(in.Name)) < 1 || len([]rune(in.Name)) > 80 {
		httpx.Error(w, 400, "name must contain 1 to 80 characters")
		return
	}
	db := h.controller.gateway.db
	tx, e := db.BeginTx(r.Context(), nil)
	if e != nil {
		sharedFail(w, e)
		return
	}
	defer tx.Rollback()
	if e = lockRequestKey(r.Context(), tx, user, request); e != nil {
		sharedFail(w, e)
		return
	}
	var rid, op string
	e = tx.QueryRowContext(r.Context(), `SELECT resource_id,operation FROM shared_request_keys WHERE actor_id=$1 AND request_id=$2`, user, request).Scan(&rid, &op)
	if e == nil {
		if op != "space" {
			sharedFail(w, errSharedConflict)
			return
		}
		x, err := scanSharedSpace(tx.QueryRowContext(r.Context(), sharedSpaceProjection+`
WHERE s.id=$1 AND s.owner_id=$2`, rid, user))
		if err != nil {
			sharedFail(w, err)
			return
		}
		if x.Name != in.Name {
			sharedFail(w, errSharedConflict)
			return
		}
		httpx.JSON(w, 200, x)
		return
	}
	if !errors.Is(e, sql.ErrNoRows) {
		sharedFail(w, e)
		return
	}
	x := sharedSpace{ID: uuid.NewString(), Name: in.Name, OwnerID: user}
	if _, e = tx.ExecContext(r.Context(), `INSERT INTO shared_spaces(id,name,owner_id) VALUES($1,$2,$3)`, x.ID, x.Name, user); e != nil {
		sharedFail(w, e)
		return
	}
	if _, e = tx.ExecContext(r.Context(), `INSERT INTO shared_request_keys(actor_id,request_id,operation,resource_id) VALUES($1,$2,'space',$3)`, user, request, x.ID); e != nil {
		sharedFail(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		sharedFail(w, e)
		return
	}
	httpx.JSON(w, 201, x)
}

func (h *MoneyHandler) createInvitation(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	sid, e := validPathID(r, "spaceID")
	if e != nil {
		httpx.Error(w, 400, "spaceID must be a UUID")
		return
	}
	in, ok := decodeShared[invitationCreateInput](w, r)
	if !ok {
		return
	}
	invitee, ei := uuid.Parse(in.InviteeID)
	req, er := uuid.Parse(in.RequestID)
	if ei != nil || er != nil {
		httpx.Error(w, 400, "invitee_id and request_id must be UUIDs")
		return
	}
	in.InviteeID = invitee.String()
	if invitee.String() == user {
		httpx.Error(w, 400, "cannot invite yourself")
		return
	}
	tx, e := h.controller.gateway.db.BeginTx(r.Context(), nil)
	if e != nil {
		sharedFail(w, e)
		return
	}
	defer tx.Rollback()
	if e = lockRequestKey(r.Context(), tx, user, req); e != nil {
		sharedFail(w, e)
		return
	}
	var ownerID string
	var member sql.NullString
	e = tx.QueryRowContext(r.Context(), `SELECT owner_id,member_id FROM shared_spaces WHERE id=$1 AND (owner_id=$2 OR member_id=$2) FOR UPDATE`, sid, user).Scan(&ownerID, &member)
	if errors.Is(e, sql.ErrNoRows) {
		sharedFail(w, e)
		return
	}
	if e != nil {
		sharedFail(w, e)
		return
	}
	if ownerID != user {
		sharedFail(w, errSharedForbidden)
		return
	}
	var rid, op string
	e = tx.QueryRowContext(r.Context(), `SELECT resource_id,operation FROM shared_request_keys WHERE actor_id=$1 AND request_id=$2`, user, req).Scan(&rid, &op)
	if e == nil {
		if op != "invitation" {
			sharedFail(w, errSharedConflict)
			return
		}
		x, err := scanInvitation(tx.QueryRowContext(r.Context(), `SELECT id,space_id,invitee_id,status FROM shared_invitations WHERE id=$1`, rid))
		if err != nil {
			sharedFail(w, err)
			return
		}
		if x.SpaceID != sid || x.InviteeID != invitee.String() {
			sharedFail(w, errSharedConflict)
			return
		}
		httpx.JSON(w, 200, x)
		return
	}
	if !errors.Is(e, sql.ErrNoRows) {
		sharedFail(w, e)
		return
	}
	if member.Valid {
		sharedFail(w, errSharedConflict)
		return
	}
	var pending string
	e = tx.QueryRowContext(r.Context(), `SELECT id FROM shared_invitations WHERE space_id=$1 AND status='pending'`, sid).Scan(&pending)
	if e == nil {
		sharedFail(w, errSharedConflict)
		return
	}
	if !errors.Is(e, sql.ErrNoRows) {
		sharedFail(w, e)
		return
	}
	x := sharedInvitation{ID: uuid.NewString(), SpaceID: sid, InviteeID: invitee.String(), Status: "pending"}
	if _, e = tx.ExecContext(r.Context(), `INSERT INTO shared_invitations(id,space_id,invitee_id,status) VALUES($1,$2,$3,'pending')`, x.ID, sid, x.InviteeID); e != nil {
		sharedFail(w, e)
		return
	}
	if _, e = tx.ExecContext(r.Context(), `INSERT INTO shared_notifications(id,recipient_id,kind,actor_id,space_id,invitation_id) VALUES($1,$2,'invitation',$3,$4,$5)`, uuid.NewString(), x.InviteeID, user, sid, x.ID); e != nil {
		sharedFail(w, e)
		return
	}
	if _, e = tx.ExecContext(r.Context(), `INSERT INTO shared_request_keys(actor_id,request_id,operation,resource_id) VALUES($1,$2,'invitation',$3)`, user, req, x.ID); e != nil {
		sharedFail(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		sharedFail(w, e)
		return
	}
	httpx.JSON(w, 201, x)
}

func scanInvitation(row rowScanner) (sharedInvitation, error) {
	var x sharedInvitation
	e := row.Scan(&x.ID, &x.SpaceID, &x.InviteeID, &x.Status)
	return x, e
}

func (h *MoneyHandler) decideInvitation(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	id, e := validPathID(r, "invitationID")
	if e != nil {
		httpx.Error(w, 400, "invitationID must be a UUID")
		return
	}
	decision := r.PathValue("decision")
	if decision != "accept" && decision != "decline" && decision != "cancel" {
		httpx.Error(w, 400, "decision must be accept, decline, or cancel")
		return
	}
	tx, e := h.controller.gateway.db.BeginTx(r.Context(), nil)
	if e != nil {
		sharedFail(w, e)
		return
	}
	defer tx.Rollback()
	var sid, owner string
	var invitee string
	var member sql.NullString
	e = tx.QueryRowContext(r.Context(), `SELECT i.space_id,i.invitee_id,s.owner_id,s.member_id
FROM shared_invitations i JOIN shared_spaces s ON s.id=i.space_id
WHERE i.id=$1 AND ($2=s.owner_id OR $2=i.invitee_id) FOR UPDATE OF s`, id, user).Scan(&sid, &invitee, &owner, &member)
	if errors.Is(e, sql.ErrNoRows) {
		sharedFail(w, e)
		return
	}
	if e != nil {
		sharedFail(w, e)
		return
	}
	x, e := scanInvitation(tx.QueryRowContext(r.Context(), `SELECT id,space_id,invitee_id,status FROM shared_invitations WHERE id=$1 FOR UPDATE`, id))
	if e != nil {
		sharedFail(w, e)
		return
	}
	if (decision == "cancel" && user != owner) || (decision != "cancel" && user != x.InviteeID) {
		sharedFail(w, errSharedForbidden)
		return
	}
	desired := map[string]string{"accept": "accepted", "decline": "declined", "cancel": "canceled"}[decision]
	if x.Status == desired {
		httpx.JSON(w, 200, x)
		return
	}
	if x.Status != "pending" {
		sharedFail(w, errSharedConflict)
		return
	}
	if decision == "accept" {
		if member.Valid {
			sharedFail(w, errSharedConflict)
			return
		}
		if _, e = tx.ExecContext(r.Context(), `UPDATE shared_spaces SET member_id=$2 WHERE id=$1`, sid, user); e != nil {
			sharedFail(w, e)
			return
		}
	}
	if _, e = tx.ExecContext(r.Context(), `UPDATE shared_invitations SET status=$2,resolved_at=NOW() WHERE id=$1`, id, desired); e != nil {
		sharedFail(w, e)
		return
	}
	if _, e = tx.ExecContext(r.Context(), `DELETE FROM shared_notifications WHERE invitation_id=$1`, id); e != nil {
		sharedFail(w, e)
		return
	}
	if e = tx.Commit(); e != nil {
		sharedFail(w, e)
		return
	}
	x.Status = desired
	httpx.JSON(w, 200, x)
}

func (h *MoneyHandler) listNotifications(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	rows, e := h.controller.gateway.db.QueryContext(r.Context(), `SELECT n.id,n.kind,n.actor_id,n.space_id,s.name,n.invitation_id,n.transaction_id,n.read_at,n.created_at FROM shared_notifications n JOIN shared_spaces s ON s.id=n.space_id WHERE n.recipient_id=$1 ORDER BY n.created_at DESC,n.id DESC`, user)
	if e != nil {
		sharedFail(w, e)
		return
	}
	defer rows.Close()
	items := []sharedNotification{}
	count := 0
	for rows.Next() {
		var x sharedNotification
		var inv, txn, read sql.NullString
		var created time.Time
		if e = rows.Scan(&x.ID, &x.Kind, &x.ActorID, &x.SpaceID, &x.SpaceName, &inv, &txn, &read, &created); e != nil {
			sharedFail(w, e)
			return
		}
		x.InvitationID = nullableString(inv)
		x.TransactionID = nullableString(txn)
		x.ReadAt = nullableString(read)
		if !read.Valid {
			count++
		}
		x.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		items = append(items, x)
	}
	if e = rows.Err(); e != nil {
		sharedFail(w, e)
		return
	}
	httpx.JSON(w, 200, notificationList{UnreadCount: count, Items: items})
}

func (h *MoneyHandler) readNotification(w http.ResponseWriter, r *http.Request) {
	user, e := currentUser(r)
	if e != nil {
		httpx.Error(w, 400, "X-Demo-User-ID must be a UUID")
		return
	}
	id, e := validPathID(r, "notificationID")
	if e != nil {
		httpx.Error(w, 400, "notificationID must be a UUID")
		return
	}
	res, e := h.controller.gateway.db.ExecContext(r.Context(), `UPDATE shared_notifications SET read_at=COALESCE(read_at,NOW()) WHERE id=$1 AND recipient_id=$2`, id, user)
	if e != nil {
		sharedFail(w, e)
		return
	}
	n, e := res.RowsAffected()
	if e != nil {
		sharedFail(w, e)
		return
	}
	if n == 0 {
		httpx.Error(w, 404, "notification not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func sharedFail(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, errSharedBad):
		httpx.Error(w, 400, e.Error())
	case errors.Is(e, errSharedForbidden):
		httpx.Error(w, 403, e.Error())
	case errors.Is(e, errSharedConflict):
		httpx.Error(w, 409, e.Error())
	case isUniqueViolation(e):
		httpx.Error(w, 409, "shared-space conflict")
	case errors.Is(e, sql.ErrNoRows):
		httpx.Error(w, 404, "resource not found")
	default:
		httpx.Error(w, 500, "shared-space operation failed")
	}
}

func isUniqueViolation(e error) bool {
	var pe *pq.Error
	return errors.As(e, &pe) && pe.Code == "23505"
}
