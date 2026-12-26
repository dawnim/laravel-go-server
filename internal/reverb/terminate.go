package reverb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/broadcast"

	"github.com/dawnim/laravel-go-server/internal/reverb/pusher"
)

// Terminate disconnects the tabs of one already revoked session. No login
// credentials are sent. The caller can safely retry a failed request.
func Terminate(ctx context.Context, baseURL, appID, appKey, appSecret, memberID string) error {
	cfg := broadcast.Reverb{URL: baseURL, AppID: appID, Key: appKey, Secret: appSecret}
	if err := cfg.Validate(); err != nil {
		return err
	}
	if memberID == "" || strings.ContainsAny(memberID, "/?#") || memberID == "." || memberID == ".." {
		return errors.New("reverb: invalid member ID")
	}
	path := "/apps/" + appID + "/users/" + url.PathEscape(memberID) + "/terminate_connections"
	q := "auth_key=" + url.QueryEscape(appKey) + "&auth_timestamp=" + strconv.FormatInt(time.Now().Unix(), 10) + "&auth_version=1.0"
	signature := pusher.HTTPSignature(appSecret, http.MethodPost, path, q)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+path+"?"+q+"&auth_signature="+signature, nil)
	if err != nil {
		return errors.New("reverb: invalid termination request")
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
		return &broadcast.RejectedError{Status: res.StatusCode, Err: fmt.Errorf("reverb: terminate returned HTTP %d", res.StatusCode)}
	}
	return nil
}
