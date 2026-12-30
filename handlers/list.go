package handlers

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/pagination"
	"go.laravel.com/web"
)

type Filters struct {
	SortBy       string `json:"sort_by"`
	SortOrder    string `json:"sort_order"`
	Page         int    `json:"page"`
	PerPage      *int   `json:"per_page"`
	Keyword      string `json:"keyword"`
	Name         string `json:"name"`
	Code         string `json:"code"`
	Username     string `json:"username"`
	Phone        string `json:"phone"`
	Status       int    `json:"status"`
	DepartmentID int64  `json:"department_id"`
}

// Sort allows each resource to expose only its sortable fields.
func Sort[T any](q *model.Builder[T], f Filters, allowed ...string) *model.Builder[T] {
	if !slices.Contains(allowed, f.SortBy) {
		return q
	}
	if f.SortOrder == "desc" {
		return q.OrderByDesc(f.SortBy)
	}
	return q.OrderBy(f.SortBy)
}

type Page[T any] struct {
	Items   []T `json:"items"`
	Total   int `json:"total"`
	Page    int `json:"page"`
	PerPage int `json:"per_page"`
}

func Filter[T any](q *model.Builder[T], f Filters, search ...string) *model.Builder[T] {
	values := map[string]string{"name": f.Name, "code": f.Code, "username": f.Username, "phone": f.Phone}
	for _, field := range search {
		if value := strings.TrimSpace(values[field]); value != "" {
			q = q.Where(field, "like", "%"+value+"%")
		}
	}
	if keyword := strings.TrimSpace(f.Keyword); keyword != "" && len(search) > 0 {
		q = q.WhereGroup(func(b *model.Builder[T]) *model.Builder[T] {
			b = b.Where(search[0], "like", "%"+keyword+"%")
			for _, field := range search[1:] {
				b = b.OrWhere(field, "like", "%"+keyword+"%")
			}
			return b
		})
	}
	if f.Status != 0 {
		q = q.WhereEq("status", f.Status)
	}
	return q
}

func (f Filters) Pagination() pagination.Page {
	size := 20
	if f.PerPage != nil && *f.PerPage > 0 {
		size = min(*f.PerPage, 500)
	}
	return pagination.Page{Number: max(f.Page, 1), Size: size}
}

func List[T any](ctx context.Context, q *model.Builder[T], f Filters, search ...string) (Page[T], error) {
	rows, err := Filter(q, f, search...).Paginate(ctx, f.Pagination())
	if err != nil {
		return Page[T]{}, err
	}
	return Page[T]{Items: rows.Items(), Total: rows.Total(), Page: rows.CurrentPage(), PerPage: rows.PerPage()}, nil
}

// ListOptions 仅供部门树、版块等小表使用，显式传 per_page=0 才加载全部选项。
func ListOptions[T any](ctx context.Context, q *model.Builder[T], f Filters, search ...string) (Page[T], error) {
	if f.PerPage == nil || *f.PerPage != 0 {
		return List(ctx, q, f, search...)
	}
	items, err := Filter(q, f, search...).Get(ctx)
	return Page[T]{Items: items, Total: len(items), Page: 1}, err
}

func Result(data any, err error) *web.Response {
	if err != nil {
		return web.Fail(err)
	}
	return OK(data)
}

func ID(r *web.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, web.Errorf(404, "记录不存在")
	}
	return id, nil
}
