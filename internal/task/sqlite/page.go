package sqlite

import (
	"context"

	"github.com/z-chenhao/assistant/internal/task"
)

// Task and execution views share the same paging order and cursor encoding.
// Callers retain their own filters and cursor scopes.
func readTaskPage[T any](ctx context.Context, r *Reader, q task.ListQuery, scope, query, refColumn string, scan func(scanner) (T, int64, error), reference func(T) string) ([]T, string, error) {
	items := []T{}
	if q.Limit == 0 {
		q.Limit = 25
	}
	cursor, err := decode(q.Cursor, scope)
	if err != nil {
		return items, "", err
	}
	args := []any{}
	if q.Query != "" {
		query += ` AND (instr(steward_task_fold(title),steward_task_fold(?))>0 OR instr(steward_task_fold(anchor_task),steward_task_fold(?))>0)`
		args = append(args, q.Query, q.Query)
	}
	if q.Cursor != "" {
		query += ` AND (created_at<? OR (created_at=? AND ` + refColumn + `<?))`
		args = append(args, cursor.At, cursor.At, cursor.Ref)
	}
	query += ` ORDER BY created_at DESC,` + refColumn + ` DESC LIMIT ?`
	args = append(args, q.Limit+1)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return items, "", err
	}
	defer rows.Close()
	var lastAt int64
	var next string
	for rows.Next() {
		item, at, err := scan(rows)
		if err != nil {
			return items, "", err
		}
		if len(items) == q.Limit {
			next = encode(scope, lastAt, reference(items[len(items)-1]))
			break
		}
		items = append(items, item)
		lastAt = at
	}
	return items, next, rows.Err()
}
