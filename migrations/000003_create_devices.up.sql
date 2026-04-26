CREATE TABLE devices (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    machine_id UUID NOT NULL REFERENCES machines(id) ON DELETE CASCADE,
    vendor_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    class TEXT NOT NULL,
    name TEXT,
    current_driver TEXT,
    status TEXT NOT NULL DEFAULT 'unknown',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT devices_class_check CHECK (class IN ('USB', 'PCI', 'Bluetooth', 'Network')),
    CONSTRAINT devices_status_check CHECK (status IN ('ok', 'error', 'missing', 'unknown')),
    UNIQUE(machine_id, vendor_id, device_id)
);

CREATE INDEX devices_machine_id_idx ON devices(machine_id);
CREATE INDEX devices_vendor_device_idx ON devices(vendor_id, device_id);
