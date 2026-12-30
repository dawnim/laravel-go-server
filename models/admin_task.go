package models

type AdminTask struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Cron     string `json:"cron"`
	Timezone string `json:"timezone"`
	NextAt   int64  `json:"next_at"`
	Enabled  bool   `json:"enabled"`
	Method   string `json:"method"`
	URL      string `json:"url"`
	Params   string `json:"params"`
	Timeout  int    `json:"timeout"`
	Retries  int    `json:"retries"`
	Overlap  string `json:"overlap"`
	Timestamps
}
