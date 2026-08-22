package handoff

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"tianyue-bastion-tunnel/internal/logbus"
	"tianyue-bastion-tunnel/internal/tunnel"
)

func TestStatusReturnsNonSecretTunnelState(t *testing.T) {
	server := tunnel.New("127.0.0.1:61211", nil)
	api := New(server, logbus.New())
	request := httptest.NewRequest(http.MethodGet, "/status", nil)
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var status struct {
		State      string `json:"state"`
		Listen     string `json:"listen"`
		Generation uint64 `json:"generation"`
	}
	if err := json.NewDecoder(response.Body).Decode(&status); err != nil {
		t.Fatal(err)
	}
	if status.State != "waiting_for_session" || status.Listen != "127.0.0.1:61211" || status.Generation != 0 {
		t.Fatalf("status body = %#v", status)
	}
}

func TestRejectsMissingFieldsAndAcceptsAnyOrigin(t *testing.T) {
	api := New(tunnel.New("127.0.0.1:61211", nil), logbus.New())
	request := httptest.NewRequest(http.MethodPost, "/session", bytes.NewBufferString(`{}`))
	request.Header.Set("Origin", "https://bastion.example.test")
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("missing fields = %d", response.Code)
	}

	request = httptest.NewRequest(http.MethodPost, "/session", bytes.NewBufferString(`{}`))
	request.Header.Set("Origin", "https://example.invalid")
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("origin should not be restricted = %d", response.Code)
	}
}
