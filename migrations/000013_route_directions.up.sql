CREATE TABLE route_directions (
    event_id TEXT NOT NULL,
    route_id TEXT NOT NULL,
    tenant_public_id TEXT NOT NULL,
    direction TEXT NOT NULL CHECK (direction IN ('from_to', 'to_from')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, route_id)
);
