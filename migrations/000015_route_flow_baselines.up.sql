CREATE TABLE route_flow_baselines (
    event_id TEXT NOT NULL,
    route_id TEXT NOT NULL,
    tenant_public_id TEXT NOT NULL,
    flow_p90 DOUBLE PRECISION NOT NULL CHECK (flow_p90 >= 0),
    frozen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (event_id, route_id)
);
