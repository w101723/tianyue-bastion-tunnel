package session

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const RC4Key = "buofbsrxpybuofbsrxpy"

type Address struct {
	Address string `json:"address"`
	Port    int    `json:"port"`
}

type Launch struct {
	Token           string    `json:"token"`
	BHWSID          string    `json:"bhwsid"`
	Domain          string    `json:"domain"`
	ServerAddresses []Address `json:"server_addresses"`
}

type Params map[string]any

func RC4(key string, input []byte) []byte {
	state := make([]byte, 256)
	for i := range state {
		state[i] = byte(i)
	}
	keyBytes := []byte(key)
	j := 0
	for i := 0; i < 256; i++ {
		j = (j + int(state[i]) + int(keyBytes[i%len(keyBytes)])) & 0xff
		state[i], state[j] = state[j], state[i]
	}
	i, j := 0, 0
	out := make([]byte, len(input))
	for n, value := range input {
		i = (i + 1) & 0xff
		j = (j + int(state[i])) & 0xff
		state[i], state[j] = state[j], state[i]
		out[n] = value ^ state[(int(state[i])+int(state[j]))&0xff]
	}
	return out
}

func decodeBase64(value string) ([]byte, error) {
	value = strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimSpace(value))
	value += strings.Repeat("=", (4-len(value)%4)%4)
	return base64.StdEncoding.DecodeString(value)
}

func ExtractJSONObject(plain string) ([]byte, error) {
	start := strings.IndexByte(plain, '{')
	if start < 0 {
		return nil, fmt.Errorf("decrypted data has no JSON object")
	}
	depth := 0
	inString := false
	escaped := false
	for i := start; i < len(plain); i++ {
		ch := plain[i]
		if inString {
			if escaped {
				escaped = false
			} else if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return []byte(plain[start : i+1]), nil
			}
		}
	}
	return nil, fmt.Errorf("decrypted JSON is truncated")
}

func DecryptLocal(local string) (Params, error) {
	ciphertext, err := decodeBase64(local)
	if err != nil {
		return nil, fmt.Errorf("decode local: %w", err)
	}
	object, err := ExtractJSONObject(string(RC4(RC4Key, ciphertext)))
	if err != nil {
		return nil, err
	}
	var param Params
	decoder := json.NewDecoder(bytes.NewReader(object))
	decoder.UseNumber()
	if err := decoder.Decode(&param); err != nil {
		return nil, fmt.Errorf("parse decrypted JSON: %w", err)
	}
	return param, nil
}

func numberToInt(value any) int {
	switch n := value.(type) {
	case json.Number:
		i, _ := strconv.Atoi(n.String())
		return i
	case float64:
		return int(n)
	case int:
		return n
	case string:
		i, _ := strconv.Atoi(n)
		return i
	default:
		return 0
	}
}

func firstAddress(value any) (Address, bool) {
	items, ok := value.([]any)
	if !ok || len(items) == 0 {
		return Address{}, false
	}
	entry, ok := items[0].(map[string]any)
	if !ok {
		return Address{}, false
	}
	address, _ := entry["address"].(string)
	port := numberToInt(entry["port"])
	return Address{Address: address, Port: port}, address != "" && port > 0
}

func Prepare(local string, launch Launch) (Params, error) {
	param, err := DecryptLocal(local)
	if err != nil {
		return nil, err
	}
	if services, ok := param["services"].([]any); ok && len(services) > 0 {
		if service, ok := services[0].(map[string]any); ok {
			for key, value := range service {
				param[key] = value
			}
			delete(param, "services")
		}
	}
	if _, ok := param["domain"]; !ok {
		param["domain"] = strings.TrimPrefix(strings.TrimPrefix(launch.Domain, "https://"), "http://")
	}
	tunnel := Address{}
	if len(launch.ServerAddresses) > 0 {
		tunnel = launch.ServerAddresses[0]
	}
	if tunnel.Address == "" {
		if address, ok := firstAddress(param["server_addresses"]); ok {
			tunnel = address
		} else if address, ok := firstAddress(param["proxy_addr"]); ok {
			tunnel = address
		}
	}
	if tunnel.Address == "" {
		host, err := url.Parse(launch.Domain)
		if err == nil && host.Hostname() != "" {
			tunnel.Address = host.Hostname()
		} else {
			tunnel.Address = strings.TrimPrefix(strings.TrimPrefix(launch.Domain, "https://"), "http://")
		}
	}
	if tunnel.Port == 0 {
		tunnel.Port = 33890
	}
	param["tunnel_server"] = map[string]any{"address": tunnel.Address, "port": tunnel.Port}
	return param, nil
}

func FetchAndPrepare(launch Launch) (Params, error) {
	domain := strings.TrimRight(launch.Domain, "/")
	endpoint := domain + "/client/protocol/getParam?token=" + url.QueryEscape(launch.Token)
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10}, // #nosec G402 -- authorized self-signed internal bastion
	}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	request, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.AddCookie(&http.Cookie{Name: "BHWSID", Value: launch.BHWSID})
	response, err := client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("getParam request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("getParam HTTP %s", response.Status)
	}
	var wire struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data []struct {
			Local string `json:"local"`
		} `json:"data"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 2*1024*1024))
	if err := decoder.Decode(&wire); err != nil {
		return nil, fmt.Errorf("decode getParam response: %w", err)
	}
	if wire.Code != 0 {
		return nil, fmt.Errorf("getParam failed: %s", wire.Msg)
	}
	if len(wire.Data) == 0 || wire.Data[0].Local == "" {
		return nil, fmt.Errorf("getParam response has no local payload")
	}
	return Prepare(wire.Data[0].Local, launch)
}
