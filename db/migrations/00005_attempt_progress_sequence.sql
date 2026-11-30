-- +goose Up
ALTER TABLE submission_attempts ADD COLUMN progress_sequence bigint NOT NULL DEFAULT 0
    CHECK (progress_sequence >= 0);

-- +goose Down
ALTER TABLE submission_attempts DROP COLUMN progress_sequence;
