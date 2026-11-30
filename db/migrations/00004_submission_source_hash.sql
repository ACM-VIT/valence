-- +goose Up
ALTER TABLE submissions ADD COLUMN source_hash text
    CHECK (source_hash IS NULL OR (source = '' AND source_hash ~ '^[0-9a-f]{64}$'));

-- +goose Down
LOCK TABLE submissions IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM submissions WHERE source_hash IS NOT NULL) THEN
        RAISE EXCEPTION 'cannot drop source_hash while blob-backed submissions exist';
    END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE submissions DROP COLUMN source_hash;
