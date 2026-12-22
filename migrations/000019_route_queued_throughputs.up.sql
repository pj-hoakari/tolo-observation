CREATE TABLE route_queued_throughputs (
    event_id TEXT NOT NULL,
    route_id TEXT NOT NULL,
    tenant_public_id TEXT NOT NULL,
    observed_at TIMESTAMPTZ NOT NULL,
    flow DOUBLE PRECISION NOT NULL CHECK (flow >= 0),
    PRIMARY KEY (event_id, route_id, observed_at)
);
