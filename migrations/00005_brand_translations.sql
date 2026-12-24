-- +goose Up
ALTER TABLE brands
    ADD COLUMN brand_name_sinhala text CHECK (length(btrim(brand_name_sinhala)) BETWEEN 1 AND 120),
    ADD COLUMN brand_name_tamil text CHECK (length(btrim(brand_name_tamil)) BETWEEN 1 AND 120);

CREATE UNIQUE INDEX brand_sinhala_unique ON brands (catalogue_normalized_label(brand_name_sinhala));
CREATE UNIQUE INDEX brand_tamil_unique ON brands (catalogue_normalized_label(brand_name_tamil));
