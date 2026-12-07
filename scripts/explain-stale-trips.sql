\set ON_ERROR_STOP on
\pset pager off
\timing on

-- Uses a temporary copy of the real schema. Public trips and their positions
-- are neither modified nor deleted. The copy disappears at ROLLBACK.
BEGIN;
CREATE TEMP TABLE trips (LIKE public.trips INCLUDING DEFAULTS INCLUDING CONSTRAINTS) ON COMMIT DROP;

-- Same expression and predicate as migrations/20261129194342_add_scale_trips_index.sql.
-- The table is empty when this index is created, so CONCURRENTLY is unnecessary here.
CREATE INDEX trips_scale_last_activity_idx
    ON trips (COALESCE(last_position_at, started_at))
    WHERE status = 'active';

INSERT INTO trips (
    id, user_id, driver_id,
    start_latitude, start_longitude, end_latitude, end_longitude,
    price, status, started_at, finished_at, last_position_at
)
SELECT
    md5('lab03-trip-' || n)::uuid,
    md5('lab03-user-' || n)::uuid,
    md5('lab03-driver-' || n)::uuid,
    59.93, 30.33, 59.94, 30.34, 1000,
    CASE WHEN n % 100 = 0 THEN 'active' ELSE 'completed' END,
    NOW() - INTERVAL '20 minutes',
    CASE WHEN n % 100 = 0 THEN NULL ELSE NOW() - INTERVAL '10 minutes' END,
    CASE
        WHEN n % 300 = 0 THEN NULL
        WHEN n % 200 = 0 THEN NOW() - INTERVAL '5 minutes'
        ELSE NOW() - INTERVAL '10 seconds'
    END
FROM generate_series(1, 50000) AS n;

ANALYZE trips;
SELECT count(*) AS total_trips,
       count(*) FILTER (WHERE status = 'active') AS active_trips,
       count(*) FILTER (
           WHERE status = 'active'
             AND COALESCE(last_position_at, started_at) < NOW() - INTERVAL '60 seconds'
       ) AS stale_trips
FROM trips;

-- A literal status also lets generic prepared plans prove the partial-index
-- predicate. The time threshold remains parameterized, as in the repository.
SET LOCAL plan_cache_mode = force_generic_plan;
PREPARE select_stale_trips(double precision) AS
SELECT id, driver_id
FROM trips
WHERE status = 'active'
  AND COALESCE(last_position_at, started_at) < NOW() - ($1 * INTERVAL '1 second')
ORDER BY COALESCE(last_position_at, started_at) ASC;

EXPLAIN (ANALYZE, BUFFERS) EXECUTE select_stale_trips(60);
DEALLOCATE select_stale_trips;
ROLLBACK;
