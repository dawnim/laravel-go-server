package routes

import (
	"go.laravel.com/routing"

	"github.com/dawnim/laravel-go-server/handlers/backups"
	"github.com/dawnim/laravel-go-server/handlers/tasks"
)

func Operations(r *routing.Router) {
	r.Get("/tasks/logs", tasks.Logs).Middleware(can("tasks.index"))
	r.Delete("/tasks/logs", tasks.DestroyLogs).Middleware(can("tasks.index"), can("tasks.destroy"))
	r.Get("/tasks", tasks.Index).Middleware(can("tasks.index"))
	r.Post("/tasks", tasks.Store).Middleware(can("tasks.store"))
	r.Get("/tasks/{id}", tasks.Show).Middleware(can("tasks.update"))
	r.Put("/tasks/{id}", tasks.Update).Middleware(can("tasks.update"))
	r.Patch("/tasks/{id}", tasks.Status).Middleware(can("tasks.update"))
	r.Delete("/tasks/{id}", tasks.Destroy).Middleware(can("tasks.destroy"))
	r.Post("/tasks/{id}/run", tasks.Run).Middleware(can("tasks.run"))

	r.Get("/backups", backups.Index).Middleware(can("backups.index"))
	r.Get("/backups/plans", backups.Plans).Middleware(can("backups.index"))
	r.Post("/backups/plans", backups.Store).Middleware(can("backups.store"))
	r.Get("/backups/plans/{id}", backups.Show).Middleware(can("backups.index"))
	r.Put("/backups/plans/{id}", backups.Update).Middleware(can("backups.update"))
	r.Patch("/backups/plans/{id}", backups.Status).Middleware(can("backups.update"))
	r.Delete("/backups/plans/{id}", backups.Destroy).Middleware(can("backups.destroy"))
	r.Post("/backups/plans/{id}/run", backups.Run).Middleware(can("backups.run"))
	r.Post("/backups/{id}/restore", backups.Restore).Middleware(can("backups.restore"))
}
