package telemetry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"

	"go.opentelemetry.io/otel/trace"
)

type traceHandler struct {
	slog.Handler
	scoped func(slog.Handler) slog.Handler
	query  string
}

type sqlQueryError interface {
	error
	SQLQuery() string
}

func NewLogger(out io.Writer, levelName, service string) (*slog.Logger, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(levelName)); err != nil {
		return nil, fmt.Errorf("parse log level: %w", err)
	}
	handler := slog.NewJSONHandler(out, &slog.HandlerOptions{Level: level})
	return slog.New(traceHandler{Handler: handler}).With("service", service), nil
}

func (h traceHandler) Handle(ctx context.Context, record slog.Record) error {
	span := trace.SpanContextFromContext(ctx)
	var traceID, spanID string
	if span.IsValid() {
		traceID, spanID = span.TraceID().String(), span.SpanID().String()
	}
	query := h.query
	record.Attrs(func(attr slog.Attr) bool {
		if value := sqlQueryFromAttr(attr); value != "" {
			query = value
			return false
		}
		return true
	})
	attrs := []slog.Attr{slog.String("trace_id", traceID), slog.String("span_id", spanID)}
	if query != "" {
		attrs = append(attrs, slog.String("sql_query", query))
	}
	handler := h.Handler.WithAttrs(attrs)
	if h.scoped != nil {
		handler = h.scoped(handler)
	}
	return handler.Handle(ctx, record)
}

func (h traceHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	attrs = slices.Clone(attrs)
	query := h.query
	for _, attr := range attrs {
		if value := sqlQueryFromAttr(attr); value != "" {
			query = value
			break
		}
	}
	return traceHandler{Handler: h.Handler, query: query, scoped: func(handler slog.Handler) slog.Handler {
		if h.scoped != nil {
			handler = h.scoped(handler)
		}
		return handler.WithAttrs(attrs)
	}}
}

func (h traceHandler) WithGroup(name string) slog.Handler {
	return traceHandler{Handler: h.Handler, query: h.query, scoped: func(handler slog.Handler) slog.Handler {
		if h.scoped != nil {
			handler = h.scoped(handler)
		}
		return handler.WithGroup(name)
	}}
}

// SQL metadata is extracted at the existing logging boundary, without importing
// repositories or logging the error a second time.
func sqlQueryFromAttr(attr slog.Attr) string {
	value := attr.Value.Resolve()
	if value.Kind() == slog.KindGroup {
		for _, child := range value.Group() {
			if query := sqlQueryFromAttr(child); query != "" {
				return query
			}
		}
		return ""
	}
	if attr.Key != "error" {
		return ""
	}
	err, ok := value.Any().(error)
	if !ok {
		return ""
	}
	var queryErr sqlQueryError
	if errors.As(err, &queryErr) {
		return queryErr.SQLQuery()
	}
	return ""
}
