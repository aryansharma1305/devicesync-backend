CREATE TABLE compatibility (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    vendor_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    os_version TEXT NOT NULL,
    recommended_driver TEXT,
    avg_score FLOAT NOT NULL DEFAULT -1,
    risk_level TEXT NOT NULL DEFAULT 'unknown',
    sample_count INT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT compatibility_avg_score_check CHECK (avg_score >= -1 AND avg_score <= 1),
    CONSTRAINT compatibility_risk_level_check CHECK (risk_level IN ('low', 'medium', 'high', 'unknown')),
    UNIQUE(vendor_id, device_id, os_version)
);

CREATE INDEX compatibility_lookup_idx ON compatibility(vendor_id, device_id, os_version);
