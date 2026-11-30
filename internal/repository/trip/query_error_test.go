package trip

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestQueryErrorPreservesCauseAndTemplate(t *testing.T) {
	const query = "INSERT INTO trip_positions (trip_id, latitude, longitude, recorded_at) VALUES ($1, $2, $3, $4)"
	cause := &pgconn.PgError{Code: "23503", Message: "foreign key violation"}
	operationErr := fmt.Errorf("failed to insert trip position: %w", cause)
	err := withQuery(query, operationErr)

	if err.Error() != operationErr.Error() {
		t.Errorf("error text = %q, want %q", err.Error(), operationErr.Error())
	}
	if !errors.Is(err, cause) {
		t.Error("query wrapper lost the original error")
	}
	var postgresErr *pgconn.PgError
	if !errors.As(err, &postgresErr) || postgresErr != cause || postgresErr.SQLState() != "23503" {
		t.Errorf("original PostgreSQL error is unavailable: %v", postgresErr)
	}
	var queryErr interface{ SQLQuery() string }
	if !errors.As(fmt.Errorf("usecase: %w", err), &queryErr) || queryErr.SQLQuery() != query {
		t.Fatal("SQL template is unavailable through the error chain")
	}
	for _, placeholder := range []string{"$1", "$2", "$3", "$4"} {
		if !strings.Contains(queryErr.SQLQuery(), placeholder) {
			t.Errorf("SQL template lost placeholder %q", placeholder)
		}
	}
}

func TestQueryErrorPreservesSentinelThroughJoinedErrors(t *testing.T) {
	cause := errors.New("connection unavailable")
	err := errors.Join(errors.New("rollback failed"), withQuery("SELECT id FROM trips WHERE id = $1", cause))
	if !errors.Is(err, cause) {
		t.Error("joined error lost the original sentinel")
	}
	var queryErr *queryError
	if !errors.As(err, &queryErr) || queryErr.Unwrap() != cause {
		t.Fatal("query wrapper is unavailable through joined errors")
	}
}
