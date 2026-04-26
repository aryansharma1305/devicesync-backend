CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE orgs (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL,
    plan TEXT NOT NULL DEFAULT 'free',
    api_key_hash TEXT UNIQUE NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT orgs_plan_check CHECK (plan IN ('free', 'pro', 'enterprise'))
);
