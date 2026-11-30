package telemetry_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/Nikola4667636/template/internal/infra/telemetry"
)

const (
	sqlLogService  = "sql-log-test-service"
	sqlLogErrorKey = "error"
)

// This diagnostic fixture exposes the same error metadata as the repository.
// Keeping argument values here verifies that logging uses Error and SQLQuery,
// rather than serializing the error's contents.
type sqlLogError struct {
	query string
	cause error
	args  []any
}

func (e *sqlLogError) Error() string    { return e.cause.Error() }
func (e *sqlLogError) Unwrap() error    { return e.cause }
func (e *sqlLogError) SQLQuery() string { return e.query }

func TestLoggerSQLQuerySingleJSONRecord(t *testing.T) {
	const query = "INSERT INTO trip_positions (trip_id, latitude) VALUES ($1, $2)"
	const argumentValue = "parameter-must-not-appear-in-logs-9d88"
	sqlErr := &sqlLogError{query: query, cause: errors.New("connection unavailable"), args: []any{argumentValue, 55.123456}}
	if len(sqlErr.args) != 2 {
		t.Fatal("test fixture must retain query arguments")
	}
	wrapped := fmt.Errorf("save position: %w", sqlErr)
	joined := errors.Join(errors.New("rollback failed"), wrapped)
	tests := []struct {
		name      string
		configure func(*slog.Logger) *slog.Logger
		attrs     []any
	}{
		{name: "direct", attrs: []any{sqlLogErrorKey, sqlErr}},
		{name: "wrapped", attrs: []any{sqlLogErrorKey, wrapped}},
		{name: "joined", attrs: []any{sqlLogErrorKey, joined}},
		{
			name:      "with error",
			configure: func(logger *slog.Logger) *slog.Logger { return logger.With(sqlLogErrorKey, wrapped) },
		},
		{
			name:      "grouped error",
			configure: func(logger *slog.Logger) *slog.Logger { return logger.WithGroup("details") },
			attrs:     []any{sqlLogErrorKey, wrapped},
		},
		{
			name: "with error before group",
			configure: func(logger *slog.Logger) *slog.Logger {
				return logger.With(sqlLogErrorKey, wrapped).WithGroup("details").With("component", "test")
			},
		},
		{
			name: "with error after group",
			configure: func(logger *slog.Logger) *slog.Logger {
				return logger.WithGroup("details").With(sqlLogErrorKey, wrapped)
			},
		},
		{
			name:  "group attribute",
			attrs: []any{slog.Group("database", slog.Any(sqlLogErrorKey, joined))},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			logger, err := telemetry.NewLogger(&out, "info", sqlLogService)
			if err != nil {
				t.Fatal(err)
			}
			if tt.configure != nil {
				logger = tt.configure(logger)
			}
			logger.ErrorContext(t.Context(), "request failed", tt.attrs...)
			if bytes.Count(out.Bytes(), []byte("\n")) != 1 {
				t.Fatalf("want exactly one JSON record, got %q", out.String())
			}
			var entry map[string]any
			if err := json.Unmarshal(out.Bytes(), &entry); err != nil {
				t.Fatalf("invalid JSON log: %v", err)
			}
			if entry["sql_query"] != query {
				t.Errorf("root sql_query = %v, want %q", entry["sql_query"], query)
			}
			if strings.Count(out.String(), `"sql_query":`) != 1 {
				t.Errorf("SQL template must occur once: %s", out.String())
			}
			if strings.Contains(out.String(), argumentValue) || strings.Contains(out.String(), "55.123456") {
				t.Error("query argument leaked into the log")
			}
			if entry["service"] != sqlLogService || entry["level"] != "ERROR" || entry["msg"] != "request failed" {
				t.Errorf("base log fields were lost: %+v", entry)
			}
			if _, ok := entry["trace_id"]; !ok {
				t.Error("trace_id must remain at the root")
			}
		})
	}
}

func TestLoggerOmitsSQLQueryForUnrelatedErrors(t *testing.T) {
	for _, attr := range []slog.Attr{
		slog.Any(sqlLogErrorKey, errors.New("invalid input")),
		slog.String(sqlLogErrorKey, "not an error value"),
		slog.Any("unrelated", &sqlLogError{query: "SELECT $1", cause: errors.New("unrelated error")}),
	} {
		var out bytes.Buffer
		logger, err := telemetry.NewLogger(&out, "info", sqlLogService)
		if err != nil {
			t.Fatal(err)
		}
		logger.ErrorContext(t.Context(), "request failed", attr)
		var entry map[string]any
		if err := json.Unmarshal(out.Bytes(), &entry); err != nil {
			t.Fatal(err)
		}
		if _, ok := entry["sql_query"]; ok {
			t.Errorf("unrelated error gained SQL metadata: %+v", entry)
		}
	}
}
