package session

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestRC4KnownVector(t *testing.T) {
	got := RC4("Key", []byte("Plaintext"))
	const want = "bbf316e8d940af0ad3"
	if hex.EncodeToString(got) != want {
		t.Fatalf("RC4 = %x, want known vector", got)
	}
}

func TestPrepareFlattensServiceAndUsesLaunchAddress(t *testing.T) {
	plain := `{"domain":"portal.internal","auth_key":"test","services":[{"device_addr":"10.0.0.5","service_port":22,"account":"root"}]}padding`
	local := base64.StdEncoding.EncodeToString(RC4(RC4Key, []byte(plain)))
	param, err := Prepare(local, Launch{Domain: "https://10.10.10.124", ServerAddresses: []Address{{Address: "10.10.10.124", Port: 33890}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := param["services"]; ok {
		t.Fatal("services was not flattened")
	}
	if param["device_addr"] != "10.0.0.5" {
		t.Fatalf("device_addr = %v", param["device_addr"])
	}
	tunnel := param["tunnel_server"].(map[string]any)
	if tunnel["address"] != "10.10.10.124" || tunnel["port"] != 33890 {
		t.Fatalf("tunnel_server = %#v", tunnel)
	}
}

func TestPrepareFallsBackToLaunchDomainHostname(t *testing.T) {
	plain := `{"auth_key":"test","services":[{"device_addr":"10.0.0.5","service_port":22}]}`
	local := base64.StdEncoding.EncodeToString(RC4(RC4Key, []byte(plain)))
	param, err := Prepare(local, Launch{Domain: "https://bastion.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	tunnel := param["tunnel_server"].(map[string]any)
	if tunnel["address"] != "bastion.example.test" || tunnel["port"] != 33890 {
		t.Fatalf("tunnel_server = %#v", tunnel)
	}
}

func TestExtractJSONObjectRespectsStrings(t *testing.T) {
	object, err := ExtractJSONObject(`junk{"message":"quote \" and brace }","nested":{"ok":true}}tail`)
	if err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal(object, &value); err != nil {
		t.Fatal(err)
	}
	if value["nested"].(map[string]any)["ok"] != true {
		t.Fatalf("unexpected object %#v", value)
	}
}
