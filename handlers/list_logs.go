package handlers

import (
	"cmp"
	"context"
	"net/netip"
	"slices"
	"strings"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/support/geoip"
)

func ListLogs[T models.AdminLoginLog | models.AdminOperationSummary | models.AdminMailLog](r *web.Request, personal bool, search ...string) *web.Response {
	f, err := r.Query[struct {
		Filters
		Sender   string `json:"sender"`
		Route    string `json:"route"`
		From     int64  `json:"from"`
		Until    int64  `json:"until"`
		IP       string `json:"ip"`
		Resource string `json:"resource"`
		Email    string `json:"email"`
		Subject  string `json:"subject"`
	}]()
	if err != nil {
		return web.Fail(err)
	}
	q := model.Query[T]().WhereEqIf(personal, "user_id", models.CurrentUser(r).ID)
	for field, value := range map[string]string{"sender": f.Sender, "route": f.Route, "ip": f.IP, "resource": f.Resource, "email": f.Email, "subject": f.Subject} {
		if value = strings.TrimSpace(value); value != "" && slices.Contains(search, field) {
			q = q.Where(field, "like", "%"+value+"%")
		}
	}
	if f.From > 0 {
		q = q.WhereGe("created_at", f.From)
	}
	if f.Until > 0 {
		q = q.WhereLt("created_at", f.Until)
	}
	if f.SortOrder == "asc" {
		q = q.OrderBy("created_at").OrderBy("id")
	} else {
		q = q.OrderByDesc("created_at").OrderByDesc("id")
	}
	page, err := List(r, q, f.Filters, search...)
	locations := LogLocations{}
	for i := range page.Items {
		switch row := any(&page.Items[i]).(type) {
		case *models.AdminLoginLog:
			row.IPLocation = locations.Lookup(r, row.IP)
		case *models.AdminOperationSummary:
			row.IPLocation = locations.Lookup(r, row.IP)
		}
	}
	return Result(page, err)
}

// LogLocations 仅在当前响应内复用属地，历史记录也使用最新离线库。
type LogLocations map[string]string

func (locations LogLocations) Lookup(ctx context.Context, ip string) string {
	if name, ok := locations[ip]; ok {
		return name
	}
	info, err := geoip.Lookup(ctx, ip)
	if err != nil {
		locations[ip] = ""
		return ""
	}
	name := info.Location
	if !info.Public {
		addr, _ := netip.ParseAddr(info.IP)
		switch {
		case addr.IsLoopback():
			name = "本机"
		case addr.IsPrivate() || addr.IsLinkLocalUnicast():
			name = "内网"
		default:
			name = "保留地址"
		}
	} else {
		isp := cmp.Or(info.ISP, info.Organization)
		if name == "未知区域" {
			name = isp
		} else if isp != "" && isp != name {
			name += " · " + isp
		}
	}
	locations[ip] = name
	return name
}
