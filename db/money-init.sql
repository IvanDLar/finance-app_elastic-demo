CREATE TABLE transactions (
  id UUID PRIMARY KEY,
  user_id UUID NOT NULL,
  description TEXT NOT NULL,
  payee TEXT NOT NULL DEFAULT '',
  amount NUMERIC(14, 2) NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'USD',
  category TEXT NOT NULL DEFAULT 'general',
  transaction_date DATE NOT NULL DEFAULT CURRENT_DATE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX transactions_user_id_date_idx ON transactions (user_id, transaction_date DESC);

-- Shared spaces are intentionally separate from private transactions and the
-- transaction analytics outbox.
CREATE TABLE IF NOT EXISTS shared_spaces (
  id UUID PRIMARY KEY,
  name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
  owner_id UUID NOT NULL,
  member_id UUID NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  CHECK (member_id IS NULL OR member_id <> owner_id)
);
CREATE INDEX IF NOT EXISTS shared_spaces_owner_idx ON shared_spaces(owner_id);
CREATE INDEX IF NOT EXISTS shared_spaces_member_idx ON shared_spaces(member_id);

CREATE TABLE IF NOT EXISTS shared_invitations (
  id UUID PRIMARY KEY,
  space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
  invitee_id UUID NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending', 'accepted', 'declined', 'canceled')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  resolved_at TIMESTAMPTZ NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS shared_invitations_one_pending_per_space
  ON shared_invitations(space_id) WHERE status = 'pending';

CREATE TABLE IF NOT EXISTS shared_request_keys (
  actor_id UUID NOT NULL,
  request_id UUID NOT NULL,
  operation TEXT NOT NULL,
  resource_id UUID NOT NULL,
  payload_hash TEXT NOT NULL DEFAULT '',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  PRIMARY KEY (actor_id, request_id)
);

CREATE TABLE IF NOT EXISTS shared_notifications (
  id UUID PRIMARY KEY,
  recipient_id UUID NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('invitation', 'comment')),
  actor_id UUID NOT NULL,
  space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
  invitation_id UUID NULL REFERENCES shared_invitations(id) ON DELETE CASCADE,
  transaction_id UUID NULL,
  read_at TIMESTAMPTZ NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS shared_notifications_recipient_created_idx
  ON shared_notifications(recipient_id, created_at DESC);

CREATE TABLE IF NOT EXISTS shared_transactions (
  id UUID PRIMARY KEY,
  space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
  user_id UUID NOT NULL,
  description TEXT NOT NULL,
  payee TEXT NOT NULL DEFAULT '',
  amount NUMERIC(14, 2) NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'USD',
  category TEXT NOT NULL DEFAULT 'general',
  transaction_date DATE NOT NULL DEFAULT CURRENT_DATE,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS shared_transactions_space_date_idx
  ON shared_transactions(space_id, transaction_date DESC, created_at DESC);

CREATE TABLE IF NOT EXISTS shared_comments (
  id UUID PRIMARY KEY,
  space_id UUID NOT NULL REFERENCES shared_spaces(id) ON DELETE CASCADE,
  transaction_id UUID NOT NULL REFERENCES shared_transactions(id) ON DELETE CASCADE,
  user_id UUID NOT NULL,
  body TEXT NOT NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS shared_comments_transaction_created_idx
  ON shared_comments(transaction_id, created_at, id);

DO $$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'shared_notifications_transaction_fk') THEN
    ALTER TABLE shared_notifications ADD CONSTRAINT shared_notifications_transaction_fk
      FOREIGN KEY (transaction_id) REFERENCES shared_transactions(id) ON DELETE CASCADE;
  END IF;
END $$;
