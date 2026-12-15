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
	ID        string `json:"id"`
	AccountID string `json:"account_id"`
	Type      string `json:"type"`
	Cost      int64  `json:"cost"`
	Status    string `json:"status"`
	Error     string `json:"error"`
}

type account struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Balance int64  `json:"balance"`
}

type messageType struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Cost int64  `json:"cost"`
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

func TestSendMessage(t *testing.T) {
	// A photo costs 5.
	const cost = 5
	before := getAccount(t, "business")

	var queued message
	status := call(t, http.MethodPost, "/v2/messages", map[string]string{
		"account_id": "business",
		"type":       "photo",
	}, &queued)
	if status != http.StatusAccepted {
		t.Fatalf("POST /v2/messages returned %d, want %d", status, http.StatusAccepted)
	}
	if queued.ID == "" || queued.Status != "queued" || queued.Type != "photo" || queued.Cost != cost {
		t.Fatalf("unexpected message after sending it: %+v", queued)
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
	// Someone else can send messages from the same account at the same time,
	// so only check that the balance went down by the cost or more.
	after := getAccount(t, "business")
	if before.Balance-after.Balance < cost {
		t.Fatalf("balance went from %d to %d, want it to go down by %d or more", before.Balance, after.Balance, cost)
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
			name:       "unknown account",
			body:       map[string]string{"account_id": "does-not-exist", "type": "text"},
			wantStatus: http.StatusForbidden,
			wantError:  "account not found",
		},
		{
			name:       "unknown type",
			body:       map[string]string{"account_id": "business", "type": "does-not-exist"},
			wantStatus: http.StatusBadRequest,
			wantError:  "unknown type of message",
		},
		{
			name:       "missing fields",
			body:       map[string]string{"account_id": "business"},
			wantStatus: http.StatusBadRequest,
			wantError:  "account_id and type are required",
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
	if !ids["personal"] || !ids["business"] {
		t.Fatalf("GET /v2/accounts returned %+v, want the personal and business accounts", accounts)
	}

	var got apiError
	if status := call(t, http.MethodGet, "/v2/accounts/does-not-exist", nil, &got); status != http.StatusNotFound {
		t.Fatalf("GET /v2/accounts/does-not-exist returned %d, want %d", status, http.StatusNotFound)
	}

	if status := call(t, http.MethodGet, "/v2/messages/does-not-exist", nil, &got); status != http.StatusNotFound {
		t.Fatalf("GET /v2/messages/does-not-exist returned %d, want %d", status, http.StatusNotFound)
	}
}

func TestMessageTypes(t *testing.T) {
	var types []messageType
	if status := call(t, http.MethodGet, "/v2/messages/types", nil, &types); status != http.StatusOK {
		t.Fatalf("GET /v2/messages/types returned %d", status)
	}
	costs := map[string]int64{}
	for _, mt := range types {
		costs[mt.ID] = mt.Cost
	}
	want := map[string]int64{"text": 1, "photo": 5, "video": 20}
	if len(costs) != len(want) {
		t.Fatalf("GET /v2/messages/types returned %+v, want %v", types, want)
	}
	for id, cost := range want {
		if costs[id] != cost {
			t.Fatalf("type %s costs %d, want %d", id, costs[id], cost)
		}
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

	icon, err := client.Get(appURL(t) + "/favicon.svg")
	if err != nil {
		t.Fatal(err)
	}
	defer icon.Body.Close()
	if icon.StatusCode != http.StatusOK || !strings.HasPrefix(icon.Header.Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("GET /favicon.svg returned %d %q, want the icon of the page", icon.StatusCode, icon.Header.Get("Content-Type"))
	}

}
