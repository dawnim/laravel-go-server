package routes

import (
	"strings"
)

type object = map[string]any

func schemaType(kind string) object {
	if val, ok := strings.CutSuffix(kind, " | null"); ok {
		return object{"anyOf": []object{schemaType(val), {"type": "null"}}}
	}
	if strings.HasPrefix(kind, "Array<") {
		return object{"type": "array", "items": schemaType(kind[6 : len(kind)-1])}
	}
	if kind == "unknown" {
		return object{}
	}
	return object{"type": kind}
}
func properties(fields map[string]string) object {
	p := object{}
	for name, kind := range fields {
		p[name] = schemaType(kind)
	}
	return object{"type": "object", "properties": p}
}

func OpenAPI(endpoints []Endpoint) object {
	paths := map[string]object{}
	for _, e := range endpoints {
		if paths[e.Path] == nil {
			paths[e.Path] = object{}
		}
		response := object{"description": "OK"}
		operation := object{"tags": []string{strings.Join(e.Category, " / ")}, "summary": e.Handler, "responses": object{"200": response}, "x-permissions": e.Permissions}
		var params []object
		for _, part := range strings.Split(e.Path, "/") {
			if strings.HasPrefix(part, "{") {
				params = append(params, object{"in": "path", "name": strings.Trim(part, "{}"), "required": true, "schema": object{"type": "string"}})
			}
		}
		if e.List {
			for _, name := range []string{"page", "per_page", "keyword"} {
				params = append(params, object{"in": "query", "name": name, "schema": object{"type": "string"}})
			}
		}
		if len(params) > 0 {
			operation["parameters"] = params
		}
		if e.Input != nil {
			operation["requestBody"] = object{"content": object{"application/json": object{"schema": properties(e.Input)}}}
		}
		if e.Output != nil {
			data := properties(e.Output)
			if e.List {
				data = object{"type": "object", "properties": object{"items": object{"type": "array", "items": data}, "total": object{"type": "integer"}, "page": object{"type": "integer"}, "per_page": object{"type": "integer"}}}
			}
			response["content"] = object{"application/json": object{"schema": object{"type": "object", "properties": object{"code": object{"type": "integer"}, "message": object{"type": "string"}, "data": data}}}}
		}
		paths[e.Path][strings.ToLower(e.Method)] = operation
	}
	return object{"openapi": "3.1.0", "info": object{"title": "TealIsle API", "version": "1.0.0"}, "paths": paths}
}
