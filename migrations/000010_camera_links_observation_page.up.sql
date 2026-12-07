ALTER TABLE camera_links
    ADD COLUMN observation_page_edge_device_id BIGINT REFERENCES edge_devices (id);

UPDATE camera_links cl
SET observation_page_edge_device_id = p.edge_device_id
FROM observation_points p
WHERE cl.observation_point_id = p.id;

ALTER TABLE camera_links
    ALTER COLUMN observation_page_edge_device_id SET NOT NULL;

CREATE INDEX camera_links_observation_page_edge_device_id_idx
    ON camera_links (observation_page_edge_device_id);

ALTER TABLE camera_links
    DROP CONSTRAINT IF EXISTS camera_links_observation_point_id_key;

ALTER TABLE camera_links
    DROP COLUMN observation_point_id;
