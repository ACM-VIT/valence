-- +goose Up
ALTER TABLE test_results ADD COLUMN checker_message text
    CHECK (octet_length(checker_message) <= 4096);

-- +goose Down
ALTER TABLE test_results DROP COLUMN checker_message;
