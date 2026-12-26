package models

type MenuAction struct{ Key, Title string }

type AdminMenu struct {
	Actions     []MenuAction `db:"-" json:"-"`
	ID          int64        `json:"id"`
	Key         string       `json:"key"`
	ParentKey   string       `json:"parent_key"`
	Title       string       `json:"title"`
	Path        string       `json:"path"`
	Icon        string       `json:"icon"`
	Type        string       `json:"type"`
	Sort        int          `json:"sort"`
	Status      int          `json:"status"`
	IsIframe    bool         `json:"is_iframe"`
	IsHidden    bool         `json:"is_hidden"`
	IsFixedTab  bool         `json:"is_fixed_tab"`
	IsKeepAlive *bool        `json:"is_keep_alive"`
	IsFullPage  bool         `json:"is_full_page"`
	Source      string       `db:"-" json:"source"`
	Children    []AdminMenu  `db:"-" json:"children,omitempty"`
	Transfers   bool         `db:"-" json:"-"`
	Timestamps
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
	// 兼容旧版代码菜单和表单，统一按外链的打开方式保存。
	if m.Type == "iframe" {
		m.Type, m.IsIframe = "link", true
	}
	m.IsIframe = m.Type == "link" && m.IsIframe
	page := m.IsPage()
	m.IsKeepAlive = new(page && (m.IsKeepAlive == nil || *m.IsKeepAlive))
	m.IsFixedTab = page && m.IsFixedTab
	m.IsFullPage = page && m.IsFullPage
	m.IsHidden = m.Type != "button" && m.IsHidden
}
