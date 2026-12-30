package models

import "strings"

type MenuAction struct{ Key, Title string }

// FieldPermission adds grants only for explicitly protected fields.
type FieldPermission struct {
	Name, Title                       string
	Read, Write, Filter, Sort, Export bool
}

func (f FieldPermission) Allows(action string) bool {
	switch action {
	case "read":
		return f.Read
	case "write":
		return f.Write
	case "filter":
		return f.Read && f.Filter
	case "sort":
		return f.Read && f.Sort
	case "export":
		return f.Read && f.Export
	}
	return false
}

// AllowField intersects the resource's field policy with the account's grants.
func AllowField(fields []FieldPermission, name, action, resource string, can func(string) bool) bool {
	for _, f := range fields {
		if f.Name != name {
			continue
		}
		return f.Allows(action) && permitted(resource+"."+name+".", action, can)
	}
	return true
}

func permitted(prefix, action string, can func(string) bool) bool {
	return can(prefix+action) && (action == "write" || action == "read" || can(prefix+"read"))
}

type FieldGrant struct {
	Name    string            `json:"name"`
	Title   string            `json:"title"`
	Actions map[string]string `json:"actions"`
}

var FieldActions = [...]string{"read", "write", "filter", "sort", "export"}

// FieldGrants returns the declared operations, optionally narrowed to the grantor.
func (m AdminMenu) FieldGrants(can func(string) bool) []FieldGrant {
	var grants []FieldGrant
	for _, f := range m.Fields {
		prefix := m.Key + "." + f.Name + "."
		actions := map[string]string{}
		for _, op := range FieldActions {
			if f.Allows(op) && (can == nil || permitted(prefix, op, can)) {
				actions[op] = prefix + op
			}
		}
		if len(actions) > 0 {
			grants = append(grants, FieldGrant{Name: f.Name, Title: f.Title, Actions: actions})
		}
	}
	return grants
}

type AdminMenu struct {
	FieldPermissions []FieldGrant      `db:"-" json:"field_permissions,omitempty"`
	Fields           []FieldPermission `db:"-" json:"-"`
	Actions          []MenuAction      `db:"-" json:"-"`
	ID               int64             `json:"id"`
	Key              string            `json:"key"`
	ParentKey        string            `json:"parent_key"`
	Title            string            `json:"title"`
	Path             string            `json:"path"`
	Icon             string            `json:"icon"`
	Type             string            `json:"type"`
	Sort             int               `json:"sort"`
	Status           int               `json:"status"`
	IsIframe         bool              `json:"is_iframe"`
	IsHidden         bool              `json:"is_hidden"`
	IsFixedTab       bool              `json:"is_fixed_tab"`
	IsKeepAlive      *bool             `json:"is_keep_alive"`
	IsFullPage       bool              `json:"is_full_page"`
	Source           string            `db:"-" json:"source"`
	Children         []AdminMenu       `db:"-" json:"children,omitempty"`
	Transfers        bool              `db:"-" json:"-"`
	Timestamps
}

// Generated resources scope each query. Other business menus require site-wide access.
func (m AdminMenu) AllowField(user *AdminUser, field, action string) bool {
	can := user.CanAll
	if strings.HasPrefix(m.Key, "app.") {
		can = user.Can
	}
	return AllowField(m.Fields, field, action, m.Key, can)
}

// MenuPermission 返回菜单的访问权限，目录不单独授权。
func MenuPermission(key, kind string) string {
	switch kind {
	case "directory":
		return ""
	case "button":
		return key
	default:
		return key + ".index"
	}
}

func (m AdminMenu) IsPage() bool {
	return m.Type == "page" || m.Type == "link" && m.IsIframe
}

// 代码菜单和在线菜单共用显示规则。页面未指定缓存时默认开启。
func (m *AdminMenu) NormalizeDisplay() {
	m.IsIframe = m.Type == "link" && m.IsIframe
	page := m.IsPage()
	m.IsKeepAlive = new(page && (m.IsKeepAlive == nil || *m.IsKeepAlive))
	m.IsFixedTab = page && m.IsFixedTab
	m.IsFullPage = page && m.IsFullPage
	m.IsHidden = m.Type != "button" && m.IsHidden
}
