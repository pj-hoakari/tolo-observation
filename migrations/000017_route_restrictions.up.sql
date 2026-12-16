CREATE TABLE route_restrictions (
    event_id TEXT NOT NULL,
    route_id TEXT NOT NULL,
    tenant_public_id TEXT NOT NULL,
    closed BOOLEAN NOT NULL,
    operated_by TEXT NOT NULL,
    operated_at TIMESTAMPTZ NOT NULL,
    delivered_closed BOOLEAN NOT NULL DEFAULT false,
    PRIMARY KEY (event_id, route_id)
);
