package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"os"

	"tianyue-bastion-tunnel/internal/handoff"
	"tianyue-bastion-tunnel/internal/logbus"
	"tianyue-bastion-tunnel/internal/tunnel"
)

func main() {
	localAddr := flag.String("listen", "0.0.0.0:61211", "SSH 隧道监听地址（默认允许本地内网访问）")
	controlAddr := flag.String("control", "127.0.0.1:61212", "浏览器 session 交接 API 监听地址（仅本机）")
	flag.Parse()

	if *localAddr == *controlAddr {
		fmt.Fprintln(os.Stderr, "-listen 与 -control 必须使用不同地址")
		os.Exit(2)
	}
	controlHost, _, err := net.SplitHostPort(*controlAddr)
	if err != nil || !net.ParseIP(controlHost).IsLoopback() {
		fmt.Fprintln(os.Stderr, "-control 必须绑定回环地址（例如 127.0.0.1:61212）")
		os.Exit(2)
	}
	logs := logbus.New()
	server := tunnel.New(*localAddr, logs)
	api := handoff.New(server, logs)
	log.Printf("本地隧道将监听 %s", *localAddr)
	log.Printf("本地交接 API: http://%s/session", *controlAddr)
	log.Printf("浏览器交接请求会使用其当前 Origin 与 domain。")

	go func() {
		if err := server.Serve(); err != nil {
			log.Fatalf("本地隧道停止: %v", err)
		}
	}()
	if err := handoff.Serve(*controlAddr, api); err != nil {
		log.Fatalf("本地交接 API 停止: %v", err)
	}
}
