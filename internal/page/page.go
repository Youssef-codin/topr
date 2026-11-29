// Package page holds the cursor-pagination shape shared by list endpoints.
package page

const (
	DefaultLimit = 20
	MaxLimit     = 100
)

type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// Limit applies the default and the cap to a requested page size.
func Limit(n int) int {
	if n <= 0 {
		return DefaultLimit
	}
	return min(n, MaxLimit)
}

// New builds a page from rows fetched with LIMIT limit+1; the extra row only
// signals that another page exists.
func New[T any](rows []T, limit int, cursor func(T) string) Page[T] {
	p := Page[T]{Items: rows}
	if len(rows) > limit {
		p.Items = rows[:limit]
		next := cursor(p.Items[limit-1])
		p.NextCursor = &next
	}
	if p.Items == nil {
		p.Items = []T{}
	}
	return p
}
