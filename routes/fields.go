package routes

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/dawnim/laravel-go-server/models"
	"go.laravel.com/web"
)

// Only opt-in resources need a second pass over their JSON envelope.
func (a Resource) policy(resource string) web.Middleware {
	return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		me := models.CurrentUser(r)
		query := r.URL.Query()
		var body map[string]any
		if r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH" {
			var err error
			body, err = r.Bind[map[string]any]()
			if err != nil {
				return web.Fail(err)
			}
		}
		var hidden []string
		for _, f := range a.Fields {
			allows := func(action string) bool { return models.AllowField(a.Fields, f.Name, action, resource, me.Can) }
			if !allows("write") {
				if r.Method == "PUT" {
					return web.Abort(403)
				}
				for key := range body {
					if strings.EqualFold(key, f.Name) {
						return web.Abort(403)
					}
				}
			}
			if (query.Has(f.Name) || query.Get("keyword") != "" && (a.Search == nil || slices.Contains(a.Search, f.Name))) && !allows("filter") ||
				query.Get("sort_by") == f.Name && !allows("sort") {
				return web.Abort(403)
			}
			if !allows("read") {
				hidden = append(hidden, f.Name)
			}
		}
		res := next(r)
		if len(hidden) == 0 || len(res.Body) == 0 || res.Status >= 300 {
			return res
		}
		var result map[string]any
		decoder := json.NewDecoder(bytes.NewReader(res.Body))
		decoder.UseNumber()
		if err := decoder.Decode(&result); err != nil {
			return web.Fail(err)
		}
		data, _ := result["data"].(map[string]any)
		rows, ok := data["items"].([]any)
		if !ok {
			if list, ok := result["data"].([]any); ok {
				rows = list
			} else {
				rows = []any{result["data"]}
			}
		}
		for _, row := range rows {
			item, _ := row.(map[string]any)
			for _, key := range hidden {
				delete(item, key)
			}
		}
		res.Body, _ = json.Marshal(result)
		return res
	})
}
