-- +goose Up
ALTER TABLE stock_locations
    ALTER COLUMN storage_location_name DROP NOT NULL,
    ADD COLUMN storage_location_name_sinhala text
        CHECK (length(catalogue_normalized_label(storage_location_name_sinhala)) BETWEEN 1 AND 120),
    ADD COLUMN storage_location_name_tamil text
        CHECK (length(catalogue_normalized_label(storage_location_name_tamil)) BETWEEN 1 AND 120),
    ADD CONSTRAINT stock_location_has_name CHECK (
        num_nonnulls(storage_location_name, storage_location_name_sinhala, storage_location_name_tamil) > 0
    );

CREATE UNIQUE INDEX stock_location_sinhala_name_unique ON stock_locations (
    catalogue_normalized_label(storage_location_name_sinhala)
) WHERE storage_location_name_sinhala IS NOT NULL;
CREATE UNIQUE INDEX stock_location_tamil_name_unique ON stock_locations (
    catalogue_normalized_label(storage_location_name_tamil)
) WHERE storage_location_name_tamil IS NOT NULL;

GRANT UPDATE (storage_location_name_sinhala, storage_location_name_tamil) ON stock_locations TO superpos_app;
