package jobs

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type taskTransport func(*http.Request) (*http.Response, error)

func (f taskTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestTaskRequests(t *testing.T) {
	for _, method := range []string{"GET", "POST", "MONITOR"} {
		t.Run(method, func(t *testing.T) {
			task := models.AdminTask{Method: method, URL: "https://example.invalid/status?key=a", Params: `{"value":"传参","ok":true}`, Retries: 2}
			client := services.PublicClient(time.Second)
			attempts := 0
			client.Transport = taskTransport(func(r *http.Request) (*http.Response, error) {
				attempts++
				if _, ok := r.Context().Deadline(); !ok {
					t.Fatal("missing request timeout")
				}
				q := r.URL.Query()
				if q.Get("key") != "a" {
					t.Fatal("original query was lost")
				}
				if method == "POST" {
					body, err := io.ReadAll(r.Body)
					r.Body.Close()
					if err != nil || r.Method != "POST" || string(body) != task.Params || r.Header.Get("Content-Type") != "application/json" {
						t.Fatalf("invalid POST: %v", err)
					}
				} else if r.Method != "GET" || q.Get("value") != "传参" || q.Get("ok") != "true" {
					t.Fatal("invalid GET or monitor query")
				}
				status := http.StatusServiceUnavailable
				if attempts == 2 {
					status = http.StatusNoContent
				}
				return &http.Response{StatusCode: status, Body: http.NoBody}, nil
			})
			code, err := runRequests(t.Context(), task, client)
			if err != nil || code != 204 || attempts != 2 {
				t.Fatalf("status %d, attempts %d: %v", code, attempts, err)
			}
		})
	}
}

func TestTaskTimeoutRetryLimit(t *testing.T) {
	client := services.PublicClient(time.Millisecond)
	attempts := 0
	client.Transport = taskTransport(func(r *http.Request) (*http.Response, error) {
		attempts++
		<-r.Context().Done()
		return nil, context.DeadlineExceeded
	})
	task := models.AdminTask{Method: "MONITOR", URL: "https://example.invalid/", Params: "{}", Retries: 2}
	if code, err := runRequests(t.Context(), task, client); err == nil || code != 0 || attempts != 3 {
		t.Fatalf("status %d, attempts %d: %v", code, attempts, err)
	}
}

func TestAvailabilityUsesReceivedStatus(t *testing.T) {
	for _, status := range []int{0, 204, 301, 403, 404, 429, 500, 503, 599} {
		for _, method := range []string{"GET", "POST", "MONITOR"} {
			client := services.PublicClient(time.Second)
			attempts := 0
			client.Transport = taskTransport(func(*http.Request) (*http.Response, error) {
				attempts++
				return &http.Response{StatusCode: status, Body: http.NoBody}, nil
			})
			task := models.AdminTask{Method: method, URL: "https://example.invalid/", Params: "{}", Retries: 1}
			code, err := runRequests(t.Context(), task, client)
			failure := status == 0 || status >= 500 || method != "MONITOR" && status >= 300
			if code != status || (err != nil) != failure || (attempts == 2) != failure {
				t.Fatalf("%s %d, attempts %d, err %v", method, code, attempts, err)
			}
		}
	}
}

func TestMonitorRejectsNoResponseWithoutLeakingQuery(t *testing.T) {
	task := models.AdminTask{Method: "MONITOR", URL: "https://example.invalid/?key=private", Params: "{}"}
	for _, failure := range []struct {
		cause error
		want  string
	}{
		{context.DeadlineExceeded, "请求超时"},
		{&net.DNSError{Name: "private"}, "域名解析失败"},
		{&tls.CertificateVerificationError{Err: errors.New("private")}, "TLS 证书验证失败"},
	} {
		client := services.PublicClient(time.Second)
		client.Transport = taskTransport(func(*http.Request) (*http.Response, error) {
			return nil, failure.cause
		})
		if code, err := runRequests(t.Context(), task, client); code != 0 || err == nil || err.Error() != failure.want {
			t.Fatalf("unexpected result %d %v", code, err)
		}
	}
}
