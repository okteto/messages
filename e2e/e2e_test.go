// Package e2e tests the Messages app through its public endpoint.
//
// APP_URL is the shared host of the application, such as
// https://messages-staging.okteto.example.com.
package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type message struct {
	ID        string   `json:"id"`
	AccountID string   `json:"account_id"`
	To        string   `json:"to"`
	Body      string   `json:"body"`
	Status    string   `json:"status"`
	Error     string   `json:"error"`
	Trace     []string `json:"trace"`
}

type account struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Balance int64  `json:"balance"`
}

type apiError struct {
	Error string `json:"error"`
}

var client = &http.Client{Timeout: 15 * time.Second}

func appURL(t *testing.T) string {
	t.Helper()
	url := strings.TrimRight(os.Getenv("APP_URL"), "/")
	if url == "" {
		t.Fatal("APP_URL is not set")
	}
	return url
}

// call sends a request and decodes the JSON response into out.
func call(t *testing.T, method, path string, body, out any) int {
	t.Helper()

	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, appURL(t)+path, reader)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s %s returned %d with a body that isn't the expected JSON: %s", method, path, resp.StatusCode, raw)
		}
	}
	return resp.StatusCode
}

func getAccount(t *testing.T, id string) account {
	t.Helper()
	var a account
	if status := call(t, http.MethodGet, "/v2/accounts/"+id, nil, &a); status != http.StatusOK {
		t.Fatalf("GET /v2/accounts/%s returned %d", id, status)
	}
	return a
}

// components returns the component of each entry of a trace, without its namespace.
func components(t *testing.T, trace []string) []string {
	t.Helper()
	names := make([]string, 0, len(trace))
	for _, entry := range trace {
		name, namespace, found := strings.Cut(entry, "@")
		if !found || name == "" || namespace == "" {
			t.Fatalf("trace entry %q isn't <component>@<namespace>", entry)
		}
		names = append(names, name)
	}
	return names
}

func TestSendMessage(t *testing.T) {
	before := getAccount(t, "demo")

	var queued message
	status := call(t, http.MethodPost, "/v2/messages", map[string]string{
		"account_id": "demo",
		"to":         "+15550100",
		"body":       "Hello from the e2e tests",
	}, &queued)
	if status != http.StatusAccepted {
		t.Fatalf("POST /v2/messages returned %d, want %d", status, http.StatusAccepted)
	}
	if queued.ID == "" || queued.Status != "queued" {
		t.Fatalf("unexpected message after sending it: %+v", queued)
	}
	if got, want := strings.Join(components(t, queued.Trace), ","), "delivery-api,accounts-grpc"; got != want {
		t.Fatalf("trace after sending is %q, want %q", got, want)
	}

	// The worker delivers the message asynchronously.
	var sent message
	deadline := time.Now().Add(60 * time.Second)
	for {
		if status := call(t, http.MethodGet, "/v2/messages/"+queued.ID, nil, &sent); status != http.StatusOK {
			t.Fatalf("GET /v2/messages/%s returned %d", queued.ID, status)
		}
		if sent.Status != "queued" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("message %s is still queued after 60s", queued.ID)
		}
		time.Sleep(500 * time.Millisecond)
	}

	if sent.Status != "sent" {
		t.Fatalf("message %s finished as %q (%s), want sent", sent.ID, sent.Status, sent.Error)
	}
	if got, want := strings.Join(components(t, sent.Trace), ","), "delivery-api,accounts-grpc,delivery-worker,accounts-grpc"; got != want {
		t.Fatalf("trace after delivery is %q, want %q", got, want)
	}

	// Other tests can send messages for the same account, so only check that
	// the balance went down.
	after := getAccount(t, "demo")
	if after.Balance >= before.Balance {
		t.Fatalf("balance went from %d to %d, want it to go down", before.Balance, after.Balance)
	}

	var list []message
	if status := call(t, http.MethodGet, "/v2/messages", nil, &list); status != http.StatusOK {
		t.Fatalf("GET /v2/messages returned %d", status)
	}
	found := false
	for _, m := range list {
		found = found || m.ID == sent.ID
	}
	if !found {
		t.Fatalf("GET /v2/messages doesn't list message %s", sent.ID)
	}
}

func TestSendMessageIsRejected(t *testing.T) {
	tests := []struct {
		name       string
		body       map[string]string
		wantStatus int
		wantError  string
	}{
		{
			name:       "account without balance",
			body:       map[string]string{"account_id": "empty", "to": "+15550100", "body": "Hello"},
			wantStatus: http.StatusForbidden,
			wantError:  "insufficient balance",
		},
		{
			name:       "unknown account",
			body:       map[string]string{"account_id": "does-not-exist", "to": "+15550100", "body": "Hello"},
			wantStatus: http.StatusForbidden,
			wantError:  "account not found",
		},
		{
			name:       "missing fields",
			body:       map[string]string{"account_id": "demo"},
			wantStatus: http.StatusBadRequest,
			wantError:  "account_id, to and body are required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got apiError
			status := call(t, http.MethodPost, "/v2/messages", tt.body, &got)
			if status != tt.wantStatus || got.Error != tt.wantError {
				t.Fatalf("got %d %q, want %d %q", status, got.Error, tt.wantStatus, tt.wantError)
			}
		})
	}
}

func TestAccounts(t *testing.T) {
	var accounts []account
	if status := call(t, http.MethodGet, "/v2/accounts", nil, &accounts); status != http.StatusOK {
		t.Fatalf("GET /v2/accounts returned %d", status)
	}
	ids := map[string]bool{}
	for _, a := range accounts {
		ids[a.ID] = true
	}
	if !ids["demo"] || !ids["empty"] {
		t.Fatalf("GET /v2/accounts returned %+v, want the demo and empty accounts", accounts)
	}

	var got apiError
	if status := call(t, http.MethodGet, "/v2/accounts/does-not-exist", nil, &got); status != http.StatusNotFound {
		t.Fatalf("GET /v2/accounts/does-not-exist returned %d, want %d", status, http.StatusNotFound)
	}

	if status := call(t, http.MethodGet, "/v2/messages/does-not-exist", nil, &got); status != http.StatusNotFound {
		t.Fatalf("GET /v2/messages/does-not-exist returned %d, want %d", status, http.StatusNotFound)
	}
}

func TestFrontend(t *testing.T) {
	resp, err := client.Get(appURL(t) + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(page), "<title>Messages</title>") {
		t.Fatalf("GET / returned %d and isn't the page of the application", resp.StatusCode)
	}

	var config struct {
		ServedBy string `json:"served_by"`
	}
	if status := call(t, http.MethodGet, "/config.json", nil, &config); status != http.StatusOK {
		t.Fatalf("GET /config.json returned %d", status)
	}
	if got := strings.Join(components(t, []string{config.ServedBy}), ","); got != "frontend" {
		t.Fatalf("the page is served by %q, want frontend", config.ServedBy)
	}
}
