package tunnel

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net"
	"sync"
	"time"

	"tianyue-bastion-tunnel/internal/bhproto"
	"tianyue-bastion-tunnel/internal/logbus"
	"tianyue-bastion-tunnel/internal/session"
)

type handshakePayload struct {
	SessionFrom  int    `json:"session_from"`
	SessionType  int    `json:"session_type"`
	AuthKey      string `json:"auth_key"`
	AccessGUID   string `json:"access_guid"`
	RoleType     int    `json:"role_type"`
	ListenType   int    `json:"listen_type"`
	LocalPort    int    `json:"local_port"`
	SourceIP     string `json:"source_ip"`
	SourcePort   int    `json:"source_port"`
	UserID       int    `json:"user_id"`
	AccountID    int    `json:"account_id"`
	Account      string `json:"account"`
	AccountFlag  int    `json:"account_flag"`
	AccountType  int    `json:"account_type"`
	CredType     int    `json:"credtype"`
	Credential   string `json:"credential"`
	DeviceID     int    `json:"device_id"`
	DeviceAddr   string `json:"device_addr"`
	ServiceID    int    `json:"service_id"`
	ServicePort  int    `json:"service_port"`
	ServiceType  int    `json:"service_type"`
	ServiceParam string `json:"service_param"`
	RoleID       int    `json:"role_id"`
	ToolName     string `json:"tool_name"`
	SUFlag       int    `json:"su_flag"`
}

func stringValue(param session.Params, key string) string {
	value, _ := param[key].(string)
	return value
}

func intValue(param session.Params, key string) int {
	switch value := param[key].(type) {
	case json.Number:
		var n int
		fmt.Sscan(value.String(), &n)
		return n
	case float64:
		return int(value)
	case int:
		return value
	case string:
		var n int
		fmt.Sscan(value, &n)
		return n
	}
	return 0
}

func HandshakeJSON(param session.Params, localPort int, sourceIP string, sourcePort int) ([]byte, error) {
	tool := stringValue(param, "tool_name")
	if tool == "" {
		tool = stringValue(param, "toolname")
	}
	if tool == "" {
		tool = "SSH"
	}
	payload := handshakePayload{
		SessionFrom: 0, SessionType: 1, AuthKey: stringValue(param, "auth_key"),
		AccessGUID: stringValue(param, "access_guid"), RoleType: 0, ListenType: 0,
		LocalPort: localPort, SourceIP: sourceIP, SourcePort: sourcePort,
		UserID: intValue(param, "user_id"), AccountID: intValue(param, "account_id"),
		Account: stringValue(param, "account"), AccountFlag: 0, AccountType: 2,
		CredType: intValue(param, "credtype"), Credential: stringValue(param, "credential"),
		DeviceID: intValue(param, "device_id"), DeviceAddr: stringValue(param, "device_addr"),
		ServiceID: intValue(param, "service_id"), ServicePort: intValue(param, "service_port"),
		ServiceType: intValue(param, "service_type"), ServiceParam: "", RoleID: intValue(param, "role_id"),
		ToolName: tool, SUFlag: 0,
	}
	return json.Marshal(payload)
}

func tunnelAddress(param session.Params) (string, int, error) {
	tunnel, ok := param["tunnel_server"].(map[string]any)
	if !ok {
		return "", 0, fmt.Errorf("missing tunnel_server")
	}
	host, _ := tunnel["address"].(string)
	port := intValue(session.Params(tunnel), "port")
	if host == "" || port == 0 {
		return "", 0, fmt.Errorf("invalid tunnel_server")
	}
	return host, port, nil
}

func tunnelTLSConfig(host string) *tls.Config {
	// The reference client negotiates TLS 1.2 with
	// ECDHE-ECDSA-AES256-SHA384. Keep its compatible suite explicitly offered:
	// Go 1.26 no longer enables CBC suites in its default TLS 1.2 client list.
	// The scope is limited to this authorized, self-signed tunnel endpoint.
	return &tls.Config{
		InsecureSkipVerify: true, // #nosec G402 -- authorized internal self-signed tunnel
		ServerName:         host,
		MinVersion:         tls.VersionTLS12,
		MaxVersion:         tls.VersionTLS12,
		CipherSuites: []uint16{
			// Go does not implement TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA384
			// (0xc024), which the Python/OpenSSL client negotiated. Offer the
			// closest Go-supported ECDSA CBC suite as well as its SHA-256 peer.
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
			tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256,
		},
	}
}

const (
	establishAttempts       = 3
	establishResponseWindow = 15 * time.Second
)

func establishWithRetry(param session.Params, localPort int, sourceIP string, report func(string, ...any)) (*tls.Conn, []byte, error) {
	var lastErr error
	for attempt := 1; attempt <= establishAttempts; attempt++ {
		remote, banner, err := establishTunnel(param, localPort, sourceIP, rand.IntN(50001)+10000, report)
		if err == nil {
			if attempt > 1 {
				report("tunnel setup succeeded on retry %d/%d", attempt, establishAttempts)
			}
			return remote, banner, nil
		}
		lastErr = err
		if attempt == establishAttempts {
			break
		}
		backoff := retryBackoff(attempt)
		report("tunnel setup attempt %d/%d failed; retrying in %s", attempt, establishAttempts, backoff)
		time.Sleep(backoff)
	}
	return nil, nil, lastErr
}

var (
	establishTunnel = establish
	retryBackoff    = func(attempt int) time.Duration {
		return time.Duration(attempt)*time.Second + time.Duration(rand.IntN(250))*time.Millisecond
	}
)

func establish(param session.Params, localPort int, sourceIP string, sourcePort int, report func(string, ...any)) (*tls.Conn, []byte, error) {
	host, port, err := tunnelAddress(param)
	if err != nil {
		return nil, nil, err
	}
	report("dialing tunnel server %s:%d", host, port)
	raw, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(port)), 10*time.Second)
	if err != nil {
		report("TCP dial to tunnel server failed: %v", err)
		return nil, nil, err
	}
	report("TCP connection to tunnel server established")
	conn := tls.Client(raw, tunnelTLSConfig(host))
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		raw.Close()
		return nil, nil, err
	}
	if err := conn.Handshake(); err != nil {
		report("TLS handshake with tunnel server failed: %v", err)
		raw.Close()
		return nil, nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		conn.Close()
		return nil, nil, err
	}
	report("TLS negotiated %s / %s", tls.VersionName(conn.ConnectionState().Version), tls.CipherSuiteName(conn.ConnectionState().CipherSuite))
	if err := bhproto.WriteFrame(conn, 0x25, 0x01, []byte{0, 1}); err != nil {
		report("BhProto control-frame write failed: %v", err)
		conn.Close()
		return nil, nil, err
	}
	report("sent BhProto control frame (10 bytes)")
	payload, err := HandshakeJSON(param, localPort, sourceIP, sourcePort)
	if err != nil {
		conn.Close()
		return nil, nil, err
	}
	if err := bhproto.WriteFrame(conn, 0x22, 0x02, payload); err != nil {
		report("BhProto session-handshake write failed: %v", err)
		conn.Close()
		return nil, nil, err
	}
	report("sent BhProto session handshake (%d byte JSON body, source_ip=%s)", len(payload), sourceIP)
	if err := conn.SetReadDeadline(time.Now().Add(establishResponseWindow)); err != nil {
		conn.Close()
		return nil, nil, err
	}
	defer conn.SetReadDeadline(time.Time{})
	for {
		frame, err := bhproto.ReadFrame(conn)
		if err != nil {
			report("BhProto first-response read failed: %v", err)
			conn.Close()
			return nil, nil, err
		}
		report("received BhProto frame subtype=0x%02x flags=0x%02x body=%d bytes", frame.Subtype, frame.Flags, len(frame.Body))
		if frame.Subtype == 0x22 {
			if frame.Flags == 0x04 {
				return conn, frame.Body, nil
			}
			conn.Close()
			return nil, nil, fmt.Errorf("tunnel handshake rejected (flags=0x%02x, body=%d bytes)", frame.Flags, len(frame.Body))
		}
	}
}

func forward(local net.Conn, remote *tls.Conn, banner []byte) {
	var closeOnce sync.Once
	closeBoth := func() {
		closeOnce.Do(func() { local.Close(); remote.Close() })
	}
	if len(banner) > 0 {
		if _, err := local.Write(banner); err != nil {
			closeBoth()
			return
		}
	}
	var group sync.WaitGroup
	group.Add(2)
	go func() {
		defer group.Done()
		defer closeBoth()
		buffer := make([]byte, 16*1024)
		for {
			n, err := local.Read(buffer)
			if n > 0 && bhproto.WriteFrame(remote, 0x22, 0x04, buffer[:n]) != nil {
				return
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer group.Done()
		defer closeBoth()
		for {
			frame, err := bhproto.ReadFrame(remote)
			if err != nil {
				return
			}
			if frame.Subtype == 0x22 && frame.Flags == 0x04 && len(frame.Body) > 0 {
				if _, err := local.Write(frame.Body); err != nil {
					return
				}
			}
		}
	}()
	group.Wait()
}

type Status struct {
	State         string    `json:"state"`
	Listen        string    `json:"listen"`
	Generation    uint64    `json:"generation"`
	ProvisionedAt time.Time `json:"provisioned_at,omitempty"`
}

type Server struct {
	listenAddr    string
	logs          *logbus.Bus
	mu            sync.RWMutex
	current       session.Params
	state         string
	generation    uint64
	provisionedAt time.Time
}

func New(listenAddr string, logs *logbus.Bus) *Server {
	return &Server{listenAddr: listenAddr, logs: logs, state: "waiting_for_session"}
}

func (server *Server) report(level, format string, args ...any) {
	if server.logs != nil {
		server.logs.Publish(level, "tunnel", format, args...)
	}
}

func (server *Server) ListenAddress() string { return server.listenAddr }

func (server *Server) SetParams(param session.Params) {
	server.mu.Lock()
	server.current = param
	server.generation++
	server.state = "ready"
	server.provisionedAt = time.Now().UTC()
	server.mu.Unlock()
}

func (server *Server) Status() Status {
	server.mu.RLock()
	defer server.mu.RUnlock()
	return Status{
		State:         server.state,
		Listen:        server.listenAddr,
		Generation:    server.generation,
		ProvisionedAt: server.provisionedAt,
	}
}

func (server *Server) markRefreshRequired(generation uint64, reason error) {
	server.mu.Lock()
	if server.generation != generation || server.state == "refresh_required" {
		server.mu.Unlock()
		return
	}
	server.state = "refresh_required"
	server.mu.Unlock()
	server.report("warn", "session refresh required after tunnel setup retries: re-open the portal connection and start the local tunnel again (%v)", reason)
}

func (server *Server) snapshot() (session.Params, uint64) {
	server.mu.RLock()
	defer server.mu.RUnlock()
	return server.current, server.generation
}

func sourceIP(param session.Params) string {
	// getParam 的 userip 是堡垒机签发/审计的客户端地址；Python 成功握手
	// 使用的正是该字段，因此优先保持与服务端会话数据一致。
	if value := stringValue(param, "userip"); net.ParseIP(value) != nil {
		return value
	}
	return "127.0.0.1"
}

func (server *Server) Serve() error {
	listener, err := net.Listen("tcp", server.listenAddr)
	if err != nil {
		return err
	}
	defer listener.Close()
	server.report("info", "SSH listener ready on %s", server.listenAddr)
	for {
		local, err := listener.Accept()
		if err != nil {
			return err
		}
		param, generation := server.snapshot()
		if param == nil {
			server.report("warn", "rejected local client %s: no active session", local.RemoteAddr())
			local.Close()
			continue
		}
		clientSourceIP := sourceIP(param)
		server.report("info", "local client connected from %s (handshake source_ip=%s)", local.RemoteAddr(), clientSourceIP)
		go func(sourceIP string, generation uint64) {
			defer local.Close()
			started := time.Now()
			remote, banner, err := establishWithRetry(param, portFromAddr(server.listenAddr), sourceIP, func(format string, args ...any) {
				server.report("info", format, args...)
			})
			if err != nil {
				server.markRefreshRequired(generation, err)
				server.report("error", "tunnel setup failed for %s after %d attempts: %v", local.RemoteAddr(), establishAttempts, err)
				return
			}
			server.report("info", "TLS/BhProto tunnel established for %s", local.RemoteAddr())
			forward(local, remote, banner)
			server.report("info", "local client %s closed after %s; reconnect SSH if the active session was interrupted", local.RemoteAddr(), time.Since(started).Round(time.Second))
		}(clientSourceIP, generation)
	}
}

func portFromAddr(address string) int {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return 0
	}
	var n int
	fmt.Sscan(port, &n)
	return n
}
