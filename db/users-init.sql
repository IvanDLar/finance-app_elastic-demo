CREATE TABLE users (
  id UUID PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  display_name TEXT NOT NULL,
  tier TEXT NOT NULL DEFAULT 'standard',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Synthetic accounts for the local user picker and two-person spending demo.
INSERT INTO users (id, email, display_name, tier)
VALUES ('00000000-0000-0000-0000-000000000001', 'alex@example.test', 'Alex Morgan', 'standard'),
       ('00000000-0000-0000-0000-000000000002', 'blair@example.test', 'Blair Chen', 'standard');
