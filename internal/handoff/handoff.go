package handoff

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"tianyue-bastion-tunnel/internal/logbus"
	"tianyue-bastion-tunnel/internal/session"
	"tianyue-bastion-tunnel/internal/tunnel"
)

type API struct {
	tunnel *tunnel.Server
	logs   *logbus.Bus
}

func New(server *tunnel.Server, logs *logbus.Bus) *API {
	return &API{tunnel: server, logs: logs}
}

func (api *API) report(level, format string, args ...any) {
	if api.logs != nil {
		api.logs.Publish(level, "handoff", format, args...)
	}
}

func (api *API) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	origin := request.Header.Get("Origin")
	if origin != "" {
		writer.Header().Set("Access-Control-Allow-Origin", origin)
		writer.Header().Set("Vary", "Origin")
	}
	if request.Method == http.MethodOptions {
		writer.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		writer.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if request.Header.Get("Access-Control-Request-Private-Network") == "true" {
			writer.Header().Set("Access-Control-Allow-Private-Network", "true")
		}
		writer.WriteHeader(http.StatusNoContent)
		return
	}
	if request.Method == http.MethodGet && request.URL.Path == "/logs/stream" {
		api.streamLogs(writer, request)
		return
	}
	if request.Method == http.MethodGet && request.URL.Path == "/status" {
		api.status(writer)
		return
	}
	if request.Method != http.MethodPost || request.URL.Path != "/session" {
		http.NotFound(writer, request)
		return
	}
	if !strings.HasPrefix(request.Header.Get("Content-Type"), "application/json") {
		http.Error(writer, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	var launch session.Launch
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 16*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&launch); err != nil {
		http.Error(writer, "invalid session payload", http.StatusBadRequest)
		return
	}
	if launch.Token == "" || launch.BHWSID == "" || launch.Domain == "" {
		http.Error(writer, "missing session fields", http.StatusBadRequest)
		return
	}
	parsedDomain, err := url.Parse(launch.Domain)
	if err != nil || parsedDomain.Scheme == "" || parsedDomain.Host == "" {
		http.Error(writer, "invalid domain", http.StatusBadRequest)
		return
	}
	api.report("info", "received browser session handoff")
	param, err := session.FetchAndPrepare(launch)
	if err != nil {
		api.report("error", "session provisioning failed: %v", err)
		http.Error(writer, "could not provision session", http.StatusBadGateway)
		return
	}
	api.tunnel.SetParams(param)
	api.report("info", "session provisioned for target %v:%v", param["device_addr"], param["service_port"])
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(map[string]string{"status": "ready", "listen": api.tunnel.ListenAddress()})
}

func (api *API) status(writer http.ResponseWriter) {
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(api.tunnel.Status())
}

func (api *API) streamLogs(writer http.ResponseWriter, request *http.Request) {
	if api.logs == nil {
		http.Error(writer, "logs unavailable", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	lastID, _ := strconv.ParseUint(request.Header.Get("Last-Event-ID"), 10, 64)
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("Connection", "keep-alive")
	for _, entry := range api.logs.Since(lastID) {
		if !writeEvent(writer, entry) {
			return
		}
	}
	flusher.Flush()
	entries, unsubscribe, ok := api.logs.Subscribe()
	if !ok {
		return
	}
	defer unsubscribe()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case entry := <-entries:
			if !writeEvent(writer, entry) {
				return
			}
			flusher.Flush()
		case <-heartbeat.C:
			if _, err := writer.Write([]byte(": ping\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeEvent(writer http.ResponseWriter, entry logbus.Entry) bool {
	payload, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	_, err = fmt.Fprintf(writer, "id: %d\ndata: %s\n\n", entry.ID, payload)
	return err == nil
}

func Serve(address string, api *API) error {
	server := &http.Server{Addr: address, Handler: api, ReadHeaderTimeout: 5 * time.Second}
	return server.ListenAndServe()
}
