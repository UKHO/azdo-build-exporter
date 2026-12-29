package azdo

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMakeHTTPRequestReturnsErrorForNonSuccessStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := AzDoClient{Client: server.Client()}
	req, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("creating request: %v", err)
	}

	if _, err := client.makeHTTPRequest(req); err == nil {
		t.Fatal("makeHTTPRequest() error = nil, want non-success HTTP status error")
	}
}
