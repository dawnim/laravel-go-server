package geoip

import (
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
)

func TestUpdateAndLookup(t *testing.T) {
	data, err := os.ReadFile("testdata/GeoIP2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	var broken atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			w.Write([]byte("broken"))
		} else {
			w.Write(data)
		}
	}))
	defer server.Close()
	m := New(Config{Enabled: true, Directory: t.TempDir(), Sources: map[string]string{"GeoLite2-City.mmdb": server.URL}})
	defer m.Close()
	if err := m.Update(t.Context()); err != nil {
		t.Fatal(err)
	}
	result, err := m.Lookup(t.Context(), "81.2.69.142")
	if err != nil || result.CountryCode != "GB" || result.Location == "" {
		t.Fatal(result, err)
	}
	broken.Store(true)
	if err := m.Update(t.Context()); err == nil {
		t.Fatal("接受了无效数据库")
	}
	result, err = m.Lookup(t.Context(), "81.2.69.142")
	if err != nil || result.CountryCode != "GB" {
		t.Fatal("更新失败破坏了已有库", err)
	}
	result, err = m.Lookup(t.Context(), "127.0.0.1")
	if err != nil || result.Location != "内网或保留地址" {
		t.Fatal(result, err)
	}
}

func TestOfflineXDB(t *testing.T) {
	m := New(Config{Enabled: true, Directory: t.TempDir()})
	defer m.Close()
	ctx := t.Context()
	ips := map[string]*xdb.Version{"223.5.5.5": xdb.IPv4, "240c::6666": xdb.IPv6}
	// 仅写一条测试记录，无需带入真实 IP 库。
	for address, v := range ips {
		const region = "中国|浙江省|杭州市|电信|CN"
		const start = xdb.HeaderInfoLength + xdb.VectorIndexRows*xdb.VectorIndexCols*xdb.VectorIndexSize
		data := make([]byte, start+v.SegmentIndexSize+len(region))
		order := binary.LittleEndian
		order.PutUint16(data, xdb.Structure30)
		order.PutUint16(data[16:], uint16(v.Id))
		order.PutUint16(data[18:], 4)
		addr := netip.MustParseAddr(address).AsSlice()
		offset := xdb.HeaderInfoLength + int(binary.BigEndian.Uint16(addr))*xdb.VectorIndexSize
		for _, i := range []int{8, 12, offset, offset + 4} {
			order.PutUint32(data[i:], start)
		}
		for i := range v.Bytes {
			data[start+v.Bytes+i] = 0xff
		}
		order.PutUint16(data[start+2*v.Bytes:], uint16(len(region)))
		order.PutUint32(data[start+2*v.Bytes+2:], uint32(start+v.SegmentIndexSize))
		copy(data[start+v.SegmentIndexSize:], region)
		if err := os.WriteFile(filepath.Join(m.Config.Directory, fmt.Sprintf("ip2region_v%d.xdb", v.Id)), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Lookup(ctx, "10.0.0.1"); err != nil || len(m.databases) != 0 {
		t.Fatal("内网不应加载数据库")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for ip := range ips {
				r, err := m.Lookup(ctx, ip)
				if err != nil || r.Province != "浙江省" || r.ISP != "电信" || r.Sources["region"] != "ip2region" {
					t.Error(r, err)
				}
			}
		})
	}
	wg.Wait()
	if err := os.WriteFile(filepath.Join(m.Config.Directory, "ip2region_v6.xdb"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.Reload(); err == nil {
		t.Fatal("接受了无效 XDB 文件")
	}
	if r, err := m.Lookup(ctx, "240c::6666"); err != nil || r.City != "杭州市" {
		t.Fatal("更新失败后应继续使用旧库", r, err)
	}
}
