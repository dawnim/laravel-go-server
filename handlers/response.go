package handlers

import "go.laravel.com/web"

func OK(data any) *web.Response {
	return web.JSON(map[string]any{"code": 200, "message": "", "data": data})
}

func Error(status int, message string) *web.Response {
	return web.JSON(map[string]any{"code": status, "message": message}).WithStatus(status)
}
