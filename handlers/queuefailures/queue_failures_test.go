package queuefailures

import "testing"

func TestFailureDiagnosticNeverIncludesJobInput(t *testing.T) {
	for _, value := range []string{"HTTP 503", "仅支持公网请求", "context deadline exceeded"} {
		if diagnostic(value) != value {
			t.Fatal("missing diagnostic", value)
		}
	}
	for _, value := range []string{"HTTP 503 token=private", "HTTP abc", "仅支持公网请求\nrequest body", "context deadline exceeded: private"} {
		if diagnostic(value) != "" {
			t.Fatal("untrusted queue error exposed")
		}
	}
}
