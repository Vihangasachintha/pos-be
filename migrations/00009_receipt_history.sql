-- +goose Up
CREATE INDEX stock_receipt_received_at_id_idx ON stock_receipts (received_at DESC, stock_receipt_id DESC);
