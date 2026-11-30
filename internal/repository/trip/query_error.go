package trip

// queryError carries only the SQL template. Query arguments can contain personal
// data and must never be attached to diagnostics.
type queryError struct {
	query string
	cause error
}

func withQuery(query string, err error) error {
	return &queryError{query: query, cause: err}
}

func (e *queryError) Error() string {
	return e.cause.Error()
}

func (e *queryError) Unwrap() error {
	return e.cause
}

func (e *queryError) SQLQuery() string {
	return e.query
}
