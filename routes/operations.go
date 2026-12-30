package routes

import (
	"go.laravel.com/routing"

	"github.com/dawnim/laravel-go-server/handlers/alerts"
	"github.com/dawnim/laravel-go-server/handlers/tasks"
)

func (d *Catalog) operations(r *routing.Router) {
	d.require(r.Get("/alerts", alerts.Index), "alerts.index")
	d.require(r.Get("/alerts/rules", alerts.Rules), "alerts.index", "alerts.rules")
	d.require(r.Put("/alerts/rules", alerts.Save), "alerts.index", "alerts.rules")
	d.require(r.Post("/alerts/preview", alerts.Preview), "alerts.index", "alerts.rules")
	d.require(r.Get("/alerts/{id}", alerts.Show), "alerts.index")
	d.require(r.Post("/alerts/{id}/actions", alerts.Resolve), "alerts.index", "alerts.resolve")
	d.require(r.Get("/tasks/logs", tasks.Logs), "tasks.index")
	d.require(r.Delete("/tasks/logs", tasks.DestroyLogs), "tasks.index", "tasks.destroy")
	d.require(r.Get("/tasks", tasks.Index), "tasks.index")
	d.require(r.Post("/tasks", tasks.Store), "tasks.store")
	d.require(r.Get("/tasks/{id}", tasks.Show), "tasks.update")
	d.require(r.Put("/tasks/{id}", tasks.Update), "tasks.update")
	d.require(r.Patch("/tasks/{id}", tasks.Status), "tasks.update")
	d.require(r.Delete("/tasks/{id}", tasks.Destroy), "tasks.destroy")
	d.require(r.Post("/tasks/{id}/run", tasks.Run), "tasks.run")
}
