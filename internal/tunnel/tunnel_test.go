package tunnel

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"testing"
	"time"

	"tianyue-bastion-tunnel/internal/session"
)

func TestTunnelTLSConfigOffersLegacyECDSACipher(t *testing.T) {
	config := tunnelTLSConfig("10.10.10.124")
	if !config.InsecureSkipVerify {
		t.Fatal("tunnel TLS config must accept the authorized self-signed certificate")
	}
	if config.ServerName != "10.10.10.124" {
		t.Fatalf("ServerName = %q", config.ServerName)
	}
	if config.MinVersion != tls.VersionTLS12 || config.MaxVersion != tls.VersionTLS12 {
		t.Fatalf("TLS versions = %d..%d, want TLS 1.2 only", config.MinVersion, config.MaxVersion)
	}
	for _, suite := range config.CipherSuites {
		if suite == tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA {
			return
		}
	}
	t.Fatal("missing ECDHE-ECDSA-AES256-SHA compatibility cipher")
}

func TestEstablishWithRetrySucceedsBeforeBanner(t *testing.T) {
	originalEstablish := establishTunnel
	originalBackoff := retryBackoff
	defer func() {
		establishTunnel = originalEstablish
		retryBackoff = originalBackoff
	}()

	attempts := 0
	establishTunnel = func(session.Params, int, string, int, func(string, ...any)) (*tls.Conn, []byte, error) {
		attempts++
		if attempts < 3 {
			return nil, nil, fmt.Errorf("temporary EOF")
		}
		return nil, []byte("SSH-2.0-test\r\n"), nil
	}
	retryBackoff = func(int) time.Duration { return 0 }

	remote, banner, err := establishWithRetry(session.Params{}, 61211, "10.88.68.31", func(string, ...any) {})
	if err != nil || remote != nil || string(banner) != "SSH-2.0-test\r\n" || attempts != 3 {
		t.Fatalf("retry result remote=%v banner=%q attempts=%d err=%v", remote, banner, attempts, err)
	}
}

func TestEstablishWithRetryExhaustsAttempts(t *testing.T) {
	originalEstablish := establishTunnel
	originalBackoff := retryBackoff
	defer func() {
		establishTunnel = originalEstablish
		retryBackoff = originalBackoff
	}()

	attempts := 0
	establishTunnel = func(session.Params, int, string, int, func(string, ...any)) (*tls.Conn, []byte, error) {
		attempts++
		return nil, nil, fmt.Errorf("temporary EOF")
	}
	retryBackoff = func(int) time.Duration { return 0 }

	_, _, err := establishWithRetry(session.Params{}, 61211, "10.88.68.31", func(string, ...any) {})
	if err == nil || attempts != establishAttempts {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}
}

func TestServerStatusTracksFreshHandoff(t *testing.T) {
	server := New("127.0.0.1:61211", nil)
	if status := server.Status(); status.State != "waiting_for_session" || status.Generation != 0 {
		t.Fatalf("initial status = %#v", status)
	}
	server.SetParams(session.Params{"auth_key": "test"})
	status := server.Status()
	if status.State != "ready" || status.Generation != 1 || status.ProvisionedAt.IsZero() {
		t.Fatalf("provisioned status = %#v", status)
	}
	server.markRefreshRequired(status.Generation, fmt.Errorf("EOF"))
	if status := server.Status(); status.State != "refresh_required" {
		t.Fatalf("failed status = %#v", status)
	}
	server.SetParams(session.Params{"auth_key": "fresh"})
	if status := server.Status(); status.State != "ready" || status.Generation != 2 {
		t.Fatalf("refreshed status = %#v", status)
	}
}

func TestHandshakeJSONFieldOrderAndCompactEncoding(t *testing.T) {
	param := session.Params{
		"auth_key": "key", "access_guid": "guid", "user_id": 1, "account_id": 2,
		"account": "root", "credtype": 1, "credential": "cred", "device_id": 3,
		"device_addr": "10.0.0.1", "service_id": 4, "service_port": 22,
		"service_type": 16, "role_id": 5, "toolname": "SSH",
	}
	got, err := HandshakeJSON(param, 61211, "127.0.0.1", 60000)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"session_from":0,"session_type":1,"auth_key":"key","access_guid":"guid","role_type":0,"listen_type":0,"local_port":61211,"source_ip":"127.0.0.1","source_port":60000,"user_id":1,"account_id":2,"account":"root","account_flag":0,"account_type":2,"credtype":1,"credential":"cred","device_id":3,"device_addr":"10.0.0.1","service_id":4,"service_port":22,"service_type":16,"service_param":"","role_id":5,"tool_name":"SSH","su_flag":0}`)
	if !bytes.Equal(got, want) {
		t.Fatalf("handshake JSON = %s\nwant = %s", got, want)
	}
}
