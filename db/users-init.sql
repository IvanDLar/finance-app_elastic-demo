CREATE TABLE users (
  id UUID PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  display_name TEXT NOT NULL,
  tier TEXT NOT NULL DEFAULT 'standard',
  identity_issuer TEXT,
  identity_subject TEXT,
  recent_page_size SMALLINT NOT NULL DEFAULT 10 CHECK (recent_page_size IN (5,10,25,50)),
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX users_identity_key ON users(identity_issuer, identity_subject)
WHERE identity_issuer IS NOT NULL AND identity_subject IS NOT NULL;

-- Synthetic accounts for the local user picker and two-person spending demo.
INSERT INTO users (id, email, display_name, tier)
VALUES ('00000000-0000-0000-0000-000000000001', 'alex@example.test', 'Alex Morgan', 'standard'),
       ('00000000-0000-0000-0000-000000000002', 'blair@example.test', 'Blair Chen', 'standard');
