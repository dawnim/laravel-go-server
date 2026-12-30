// Package geoip 提供容器管理的离线 IP 查询、数据库状态、原子更新和自定义解析器。
package geoip

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
	"github.com/oschwald/maxminddb-golang/v2"
	laravel "go.laravel.com"
)

// DefaultSources 可在配置中替换为自建镜像；五类文件独立验证和更新。
func DefaultSources() map[string]string {
	return map[string]string{
		"GeoLite2-City.mmdb":    "https://github.com/P3TERX/GeoLite.mmdb/releases/latest/download/GeoLite2-City.mmdb",
		"GeoLite2-Country.mmdb": "https://github.com/P3TERX/GeoLite.mmdb/releases/latest/download/GeoLite2-Country.mmdb",
		"GeoLite2-ASN.mmdb":     "https://github.com/P3TERX/GeoLite.mmdb/releases/latest/download/GeoLite2-ASN.mmdb",
		"ip2region_v4.xdb":      "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v4.xdb",
		"ip2region_v6.xdb":      "https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v6.xdb",
	}
}

type Result struct {
	IP             string            `json:"ip"`
	CountryCode    string            `json:"country_code"`
	Country        string            `json:"country"`
	Province       string            `json:"province"`
	City           string            `json:"city"`
	ISP            string            `json:"isp"`
	ASN            uint              `json:"asn"`
	Organization   string            `json:"organization"`
	TimeZone       string            `json:"time_zone"`
	Latitude       float64           `json:"latitude"`
	Longitude      float64           `json:"longitude"`
	AccuracyRadius uint              `json:"accuracy_radius"`
	Location       string            `json:"location"`
	Public         bool              `json:"public"`
	Sources        map[string]string `json:"sources"`
}

type Config struct {
	Enabled   bool
	Directory string
	Sources   map[string]string
}

type Status struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	UpdatedAt int64  `json:"updated_at"`
	Ready     bool   `json:"ready"`
	Error     string `json:"error,omitempty"`
}

type database struct {
	info   os.FileInfo
	mmdb   *maxminddb.Reader
	xdb    *xdb.Searcher
	status Status
}

type Resolver func(context.Context, netip.Addr, *Result) error

type Manager struct {
	Config    Config
	Client    *http.Client
	mu        sync.RWMutex
	update    sync.Mutex
	checked   time.Time
	databases map[string]*database
	resolvers []Resolver
}

func Lookup(ctx context.Context, ip string) (Result, error) {
	return laravel.ServicesOf[*Manager](ctx).Lookup(ctx, ip)
}

// Region 仅公开国内省份或境外国别。
func Region(ctx context.Context, ip string) string {
	result, err := Lookup(ctx, ip)
	if err != nil || !result.Public {
		return ""
	}
	if result.CountryCode == "CN" {
		return cmp.Or(result.Province, result.Country)
	}
	return result.Country
}

// New 不启动后台任务，首次查询公网地址时才加载本地文件。
func New(cfg Config) *Manager {
	if cfg.Sources == nil {
		cfg.Sources = DefaultSources()
	}
	return &Manager{Config: cfg, Client: &http.Client{Timeout: 5 * time.Minute}, databases: map[string]*database{}}
}

func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, db := range m.databases {
		if db.mmdb != nil {
			_ = db.mmdb.Close()
		}
	}
	clear(m.databases)
	m.checked = time.Time{}
	return nil
}

// Extend 在内置解析完成后补充或覆盖字段，不允许解析器保留 Result 指针。
func (m *Manager) Extend(resolver Resolver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resolvers = append(m.resolvers, resolver)
}

// 同时读库的请求共享读锁。仅首次访问和一分钟检查到期后使用写锁。
func (m *Manager) readLock() {
	m.mu.RLock()
	if time.Since(m.checked) >= time.Minute {
		m.mu.RUnlock()
		_ = m.Reload()
		m.mu.RLock()
	}
}

func (m *Manager) Status() []Status {
	m.readLock()
	defer m.mu.RUnlock()
	rows := []Status{}
	for _, db := range m.databases {
		rows = append(rows, db.status)
	}
	slices.SortFunc(rows, func(a, b Status) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

// 两种读库都只持有内存，应用无需常驻定时器或打开文件。
func open(path, name string, stat os.FileInfo) (*database, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	db := &database{info: stat, status: Status{Name: name, Size: stat.Size(), UpdatedAt: stat.ModTime().Unix(), Ready: true}}
	if strings.HasSuffix(name, ".xdb") {
		header, err := xdb.NewHeader(data)
		if err != nil {
			return nil, err
		}
		v, err := xdb.VersionFromHeader(header)
		if err != nil {
			return nil, err
		}
		if name != fmt.Sprintf("ip2region_v%d.xdb", v.Id) {
			return nil, errors.New("IP 数据库类型不匹配")
		}
		const indexEnd = xdb.HeaderInfoLength + xdb.VectorIndexSize*xdb.VectorIndexRows*xdb.VectorIndexCols
		if header.StartIndexPtr < indexEnd || header.EndIndexPtr < header.StartIndexPtr || int(header.EndIndexPtr)+v.SegmentIndexSize > len(data) {
			return nil, errors.New("不完整的 XDB 数据库")
		}
		db.xdb, err = xdb.NewWithBuffer(v, data)
		return db, err
	}
	db.mmdb, err = maxminddb.OpenBytes(data)
	if err != nil {
		return nil, err
	}
	expected := strings.TrimSuffix(strings.TrimPrefix(name, "GeoLite2-"), ".mmdb")
	if !strings.Contains(db.mmdb.Metadata.DatabaseType, expected) {
		_ = db.mmdb.Close()
		return nil, errors.New("IP 数据库类型不匹配")
	}
	return db, nil
}

// 其他进程替换文件后，下一次查询最多一分钟即可读到新库。
func (m *Manager) Reload() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.Config.Enabled {
		return nil
	}
	m.checked = time.Now()
	var failures []error
	for name := range m.Config.Sources {
		path := filepath.Join(m.Config.Directory, name)
		stat, err := os.Stat(path)
		old := m.databases[name]
		if err == nil && old != nil && old.info != nil && os.SameFile(old.info, stat) && old.info.Size() == stat.Size() && old.info.ModTime().Equal(stat.ModTime()) {
			old.status.Error = ""
			continue
		}
		var next *database
		if err == nil {
			next, err = open(path, name, stat)
		}
		if err != nil {
			if old == nil {
				old = &database{status: Status{Name: name}}
				m.databases[name] = old
			}
			old.status.Error = "IP 数据库不可用"
			if !os.IsNotExist(err) {
				failures = append(failures, fmt.Errorf("%s: %w", name, err))
			}
			continue
		}
		m.databases[name] = next
		if old != nil && old.mmdb != nil {
			_ = old.mmdb.Close()
		}
	}
	return errors.Join(failures...)
}

func (m *Manager) Update(ctx context.Context) error {
	m.update.Lock()
	defer m.update.Unlock()
	if !m.Config.Enabled {
		return nil
	}
	if err := os.MkdirAll(m.Config.Directory, 0750); err != nil {
		return err
	}
	var failures []error
	for name, url := range m.Config.Sources {
		if filepath.Base(name) != name {
			failures = append(failures, errors.New("IP 数据库名称无效"))
			continue
		}
		if err := m.download(ctx, name, url); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}
	failures = append(failures, m.Reload())
	return errors.Join(failures...)
}

func (m *Manager) download(ctx context.Context, name, url string) error {
	target := filepath.Join(m.Config.Directory, name)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if stat, err := os.Stat(target); err == nil {
		request.Header.Set("If-Modified-Since", stat.ModTime().UTC().Format(http.TimeFormat))
	}
	response, err := m.Client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified {
		return nil
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("IP 数据库下载失败: HTTP %d", response.StatusCode)
	}
	file, err := os.CreateTemp(m.Config.Directory, ".geoip-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	size, err := io.Copy(file, io.LimitReader(response.Body, (128<<20)+1))
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if size > 128<<20 {
		return errors.New("IP 数据库超过 128 MB")
	}
	stat, err := os.Stat(file.Name())
	if err != nil {
		return err
	}
	db, err := open(file.Name(), name, stat)
	if err != nil {
		return err
	}
	if db.mmdb != nil {
		defer db.mmdb.Close()
		if err := db.mmdb.Verify(); err != nil {
			return err
		}
	}
	if modified, err := http.ParseTime(response.Header.Get("Last-Modified")); err == nil {
		if err := os.Chtimes(file.Name(), time.Now(), modified); err != nil {
			return err
		}
	}
	return os.Rename(file.Name(), target)
}

var specialPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001:db8::/32"),
}

func (m *Manager) Lookup(ctx context.Context, ip string) (Result, error) {
	result := Result{IP: ip, Sources: map[string]string{}, Location: "未知区域"}
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return result, errors.New("无效的 IP 地址")
	}
	address = address.Unmap()
	result.IP = address.String()
	if !address.IsGlobalUnicast() || address.IsPrivate() || slices.ContainsFunc(specialPrefixes, func(prefix netip.Prefix) bool { return prefix.Contains(address) }) {
		result.Location = "内网或保留地址"
		return result, nil
	}
	result.Public = true
	if !m.Config.Enabled {
		return result, nil
	}
	m.readLock()
	type names struct {
		Names map[string]string `maxminddb:"names"`
	}
	var record struct {
		Country struct {
			ISO   string            `maxminddb:"iso_code"`
			Names map[string]string `maxminddb:"names"`
		} `maxminddb:"country"`
		Subdivisions []names `maxminddb:"subdivisions"`
		City         names   `maxminddb:"city"`
		Location     struct {
			TimeZone       string  `maxminddb:"time_zone"`
			Latitude       float64 `maxminddb:"latitude"`
			Longitude      float64 `maxminddb:"longitude"`
			AccuracyRadius uint    `maxminddb:"accuracy_radius"`
		} `maxminddb:"location"`
	}
	for _, name := range []string{"City", "Country"} {
		db := m.databases["GeoLite2-"+name+".mmdb"]
		if db != nil && db.mmdb != nil && db.mmdb.Lookup(address).Decode(&record) == nil && record.Country.ISO != "" {
			result.Sources["region"] = "geolite2_" + strings.ToLower(name)
			break
		}
	}
	result.CountryCode = record.Country.ISO
	result.Country = cmp.Or(record.Country.Names["zh-CN"], record.Country.Names["en"])
	result.City = cmp.Or(record.City.Names["zh-CN"], record.City.Names["en"])
	if len(record.Subdivisions) > 0 {
		result.Province = cmp.Or(record.Subdivisions[0].Names["zh-CN"], record.Subdivisions[0].Names["en"])
	}
	result.TimeZone = record.Location.TimeZone
	result.Latitude = record.Location.Latitude
	result.Longitude = record.Location.Longitude
	result.AccuracyRadius = record.Location.AccuracyRadius
	name := "ip2region_v6.xdb"
	if address.Is4() {
		name = "ip2region_v4.xdb"
	}
	if db := m.databases[name]; db != nil && db.xdb != nil {
		// 全内存模式复制 Searcher 以隔离 SDK 每次查询写入的 IO 计数，共享只读数据库缓冲区。
		searcher := *db.xdb
		region, _ := searcher.Search(address.AsSlice())
		parts := strings.Split(region, "|")
		if len(parts) == 5 && (parts[4] == "CN" || result.CountryCode == "") {
			for i, v := range parts {
				if v == "0" {
					parts[i] = ""
				}
			}
			result.Country, result.Province, result.City, result.ISP, result.CountryCode = parts[0], parts[1], parts[2], parts[3], parts[4]
			result.Sources["region"] = "ip2region"
			if result.ISP != "" {
				result.Sources["isp"] = "ip2region"
			}
		}
	}
	if db := m.databases["GeoLite2-ASN.mmdb"]; db != nil && db.mmdb != nil {
		var asn struct {
			Number       uint   `maxminddb:"autonomous_system_number"`
			Organization string `maxminddb:"autonomous_system_organization"`
		}
		if db.mmdb.Lookup(address).Decode(&asn) == nil && asn.Number != 0 {
			result.ASN, result.Organization = asn.Number, asn.Organization
			result.Sources["asn"] = "geolite2_asn"
		}
	}
	resolvers := slices.Clone(m.resolvers)
	m.mu.RUnlock()
	for _, resolver := range resolvers {
		if err := resolver(ctx, address, &result); err != nil {
			return result, err
		}
	}
	parts := []string{result.Country, result.Province, result.City}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	if len(parts) > 0 {
		result.Location = strings.Join(slices.Compact(parts), " ")
	}
	return result, nil
}
