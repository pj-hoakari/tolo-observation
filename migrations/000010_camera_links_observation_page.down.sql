DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM camera_links) THEN
        RAISE EXCEPTION 'cannot downgrade while camera links exist';
    END IF;
END $$;

ALTER TABLE camera_links
    ADD COLUMN observation_point_id BIGINT NOT NULL UNIQUE REFERENCES observation_points (id);

DROP INDEX IF EXISTS camera_links_observation_page_edge_device_id_idx;

ALTER TABLE camera_links
    DROP COLUMN observation_page_edge_device_id;
