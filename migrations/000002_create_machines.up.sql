CREATE TABLE machines (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    machine_hash TEXT UNIQUE NOT NULL,
    os TEXT NOT NULL,
    os_version TEXT NOT NULL,
    org_id UUID NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT machines_os_check CHECK (os IN ('windows', 'linux', 'darwin'))
);

CREATE INDEX machines_org_id_idx ON machines(org_id);
