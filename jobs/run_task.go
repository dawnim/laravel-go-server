package jobs

import (
	"context"
	"crypto/tls"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/queue"

	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type RunTask struct {
	ID     int64 `json:"id"`
	Manual bool  `json:"manual"`
}

func (RunTask) JobOptions() queue.Options {
	return queue.Options{Queue: "parallel", Tries: 1, Timeout: 2 * time.Minute}
}

func (j RunTask) Handle(ctx context.Context) error {
	task, err := model.Find[models.AdminTask](ctx, j.ID)
	if db.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !task.Enabled && !j.Manual {
		return nil
	}
	lock := cache.Lock(fmt.Sprintf(services.LockTask, fmt.Sprintf("http:%d", task.ID)), 3*time.Minute)
	_, err = lock.Run(ctx, func(ctx context.Context) error {
		log := models.AdminTaskLog{TaskID: task.ID, Name: task.Name, CreatedAt: date.Now(ctx).Unix(), Status: "success"}
		start := time.Now()
		err := services.ValidateTask(ctx, &task)
		if err == nil {
			client := services.PublicClient(time.Duration(task.Timeout) * time.Second)
			log.Code, err = runRequests(ctx, task, client)
		}
		log.DurationMs = time.Since(start).Milliseconds()
		if err != nil {
			log.Status, log.Error = "failed", err.Error()
		}
		if saveErr := model.Create(ctx, &log); saveErr != nil {
			return errors.Join(err, saveErr)
		}
		services.TaskAlert(ctx, task.ID, err != nil)
		return err
	})
	return err
}

func runRequests(ctx context.Context, task models.AdminTask, client *http.Client) (int, error) {
	for attempt := 0; ; attempt++ {
		code, err := request(ctx, task, client)
		if err == nil || attempt >= task.Retries || ctx.Err() != nil {
			return code, err
		}
	}
}

func request(ctx context.Context, task models.AdminTask, client *http.Client) (int, error) {
	method := task.Method
	if method == "MONITOR" {
		method = http.MethodGet
	}
	var body io.Reader
	if method == http.MethodPost {
		body = strings.NewReader(task.Params)
	} else {
		target, _ := url.Parse(task.URL)
		query := target.Query()
		var params map[string]any
		if err := json.Unmarshal([]byte(task.Params), &params); err != nil {
			return 0, err
		}
		for k, v := range params {
			query.Set(k, fmt.Sprint(v))
		}
		target.RawQuery = query.Encode()
		task.URL = target.String()
	}
	req, err := http.NewRequestWithContext(ctx, method, task.URL, body)
	if err != nil {
		return 0, errors.New("地址格式无效")
	}
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := client.Do(req)
	if err != nil {
		var certificate *tls.CertificateVerificationError
		var dns *net.DNSError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return 0, errors.New("请求超时")
		case errors.As(err, &certificate):
			return 0, errors.New("TLS 证书验证失败")
		case errors.As(err, &dns):
			return 0, errors.New("域名解析失败")
		default:
			return 0, errors.New("请求失败，请检查地址、网络、证书或超时时间")
		}
	}
	response.Body.Close()
	if task.Method == "MONITOR" && response.StatusCode != 0 && response.StatusCode/100 != 5 {
		return response.StatusCode, nil
	}
	if response.StatusCode/100 != 2 {
		return response.StatusCode, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return response.StatusCode, nil
}
