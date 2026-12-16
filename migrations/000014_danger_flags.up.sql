CREATE TABLE danger_flags (
    id BIGSERIAL PRIMARY KEY,
    event_id TEXT NOT NULL,
    point_id TEXT NOT NULL,
    route_id TEXT NOT NULL,
    tenant_public_id TEXT NOT NULL,
    recorded_capacity DOUBLE PRECISION,
    raised_by TEXT NOT NULL,
    raised_at TIMESTAMPTZ NOT NULL,
    lowered_by TEXT,
    lowered_at TIMESTAMPTZ,
    up_sent_at TIMESTAMPTZ,
    down_sent_at TIMESTAMPTZ,
    CHECK ((point_id = '') <> (route_id = ''))
);

CREATE UNIQUE INDEX danger_flags_raised ON danger_flags (event_id, point_id, route_id) WHERE lowered_at IS NULL;

CREATE INDEX danger_flags_event ON danger_flags (event_id);
