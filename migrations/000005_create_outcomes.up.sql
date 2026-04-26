CREATE TABLE outcomes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    machine_id UUID NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    vendor_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    driver_version TEXT NOT NULL,
    os_version TEXT NOT NULL,
    result TEXT NOT NULL,
    error_code TEXT,
    reported_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT outcomes_result_check CHECK (result IN ('success', 'failure', 'partial'))
);

CREATE INDEX outcomes_machine_id_idx ON outcomes(machine_id);
CREATE INDEX outcomes_compatibility_recalc_idx ON outcomes(vendor_id, device_id, os_version, reported_at DESC);
