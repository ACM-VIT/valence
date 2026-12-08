-- +goose Up
CREATE INDEX submissions_active_user_idx ON submissions (user_id) WHERE status <> 'finalized';

-- +goose Down
DROP INDEX submissions_active_user_idx;
