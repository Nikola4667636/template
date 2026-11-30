-- +goose NO TRANSACTION

-- +goose Up
SELECT 'up SQL query';

CREATE INDEX CONCURRENTLY trips_scale_last_activity_idx
    ON trips (
        COALESCE(last_position_at, started_at)
    )
    WHERE status = 'active';

-- +goose Down
DROP INDEX CONCURRENTLY trips_scale_last_activity_idx;
