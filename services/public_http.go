package services

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"go.laravel.com/web"
)

func PublicURL(raw string) (*url.URL, error) {
	target, err := url.Parse(raw)
	if err != nil || target.Hostname() == "" || target.User != nil || target.Fragment != "" || target.Scheme != "https" && target.Scheme != "http" {
		return nil, web.Errorf(422, "请输入不含凭证的 HTTP 或 HTTPS 地址")
	}
	if ip, err := netip.ParseAddr(target.Hostname()); strings.EqualFold(strings.TrimSuffix(target.Hostname(), "."), "localhost") || err == nil && !PublicAddress(ip) {
		return nil, web.Errorf(422, "仅支持公网请求")
	}
	return target, nil
}

func PublicClient(timeout time.Duration) *http.Client {
	dialer := net.Dialer{Control: publicOnly}
	return &http.Client{
		Transport:     &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       timeout,
	}
}

// Check the exact address used by the socket, including after DNS resolution.
func publicOnly(_, address string, _ syscall.RawConn) error {
	peer, err := netip.ParseAddrPort(address)
	if err != nil || !PublicAddress(peer.Addr()) {
		return errors.New("仅支持公网请求")
	}
	return nil
}

var privateNetworks = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16"),
}

func PublicAddress(addr netip.Addr) bool {
	ip := addr.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, network := range privateNetworks {
		if network.Contains(ip) {
			return false
		}
	}
	return true
}
