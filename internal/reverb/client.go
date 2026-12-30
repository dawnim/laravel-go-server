package reverb

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/broadcast"

	"github.com/dawnim/laravel-go-server/internal/reverb/pusher"
)

// Terminate disconnects the tabs of one already revoked session. No login
// credentials are sent. The caller can safely retry a failed request.
func Terminate(ctx context.Context, baseURL, appID, appKey, appSecret, memberID string) error {
	if memberID == "" || strings.ContainsAny(memberID, "/?#") || memberID == "." || memberID == ".." {
		return errors.New("reverb: invalid member ID")
	}
	cfg := broadcast.Reverb{URL: baseURL, AppID: appID, Key: appKey, Secret: appSecret}
	return request(ctx, cfg, http.MethodPost, "/users/"+url.PathEscape(memberID)+"/terminate_connections", url.Values{}, nil)
}

// Channels queries a single gateway's signed internal API, never a public socket.
func Channels(ctx context.Context, baseURL, appID, appKey, appSecret, prefix string) ([]string, error) {
	cfg := broadcast.Reverb{URL: baseURL, AppID: appID, Key: appKey, Secret: appSecret}
	var response struct {
		Channels map[string]struct{} `json:"channels"`
	}
	err := request(ctx, cfg, http.MethodGet, "/channels", url.Values{"filter_by_prefix": {prefix}}, &response)
	return slices.Collect(maps.Keys(response.Channels)), err
}

func request(ctx context.Context, cfg broadcast.Reverb, method, endpoint string, params url.Values, result any) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	path := "/apps/" + cfg.AppID + endpoint
	params.Set("auth_key", cfg.Key)
	params.Set("auth_timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	params.Set("auth_version", "1.0")
	q := params.Encode()
	signature := pusher.HTTPSignature(cfg.Secret, method, path, q)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(cfg.URL, "/")+path+"?"+q+"&auth_signature="+signature, nil)
	if err != nil {
		return errors.New("reverb: invalid request")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		// Strip the URL with its signed query from any errors returned to the host.
		var u *url.Error
		if errors.As(err, &u) {
			return u.Err
		}
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &broadcast.RejectedError{Status: res.StatusCode, Err: fmt.Errorf("reverb: gateway returned HTTP %d", res.StatusCode)}
	}
	if result != nil {
		return json.UnmarshalRead(res.Body, result)
	}
	return nil
}
