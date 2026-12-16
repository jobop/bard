// The sample runs one private relay per sandbox. Loopback addresses of
// the registry and the three native daemons are identical on every host.
// E2B terminates authenticated WSS. No arbitrary forwarding destinations.
package main

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"golang.org/x/net/websocket"
)

type target struct{ Host, Token string }

func addr(port string) string { return "127.0.0.1:" + port }

func pipe(c net.Conn, ws *websocket.Conn) {
	defer c.Close()
	defer ws.Close()
	ws.PayloadType = websocket.BinaryFrame
	go func() { io.Copy(ws, c); ws.Close() }()
	io.Copy(c, ws)
}

func client(l net.Listener, peer target, port string) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			cfg, err := websocket.NewConfig("wss://"+peer.Host+"/"+port, "https://"+peer.Host)
			if err != nil {
				return
			}
			cfg.Header.Set("e2b-traffic-access-token", peer.Token)
			cfg.Dialer = &net.Dialer{Timeout: 6 * time.Second}
			ws, err := websocket.DialConfig(cfg)
			if err != nil {
				log.Print("private connection unavailable on ", port)
				return
			}
			pipe(c, ws)
		}()
	}
}

func main() {
	var peers map[string]target
	if err := json.NewDecoder(os.Stdin).Decode(&peers); err != nil {
		log.Fatal("invalid routing table")
	}
	for _, port := range []string{"28700", "28701", "28702", "28703"} {
		if peer, ok := peers[port]; ok {
			if peer.Host == "" || peer.Token == "" {
				log.Fatal("private ingress required")
			}
			l, err := net.Listen("tcp", addr(port))
			if err != nil {
				log.Fatal(err)
			}
			go client(l, peer, port)
			continue
		}
		http.Handle("/"+port, websocket.Handler(func(ws *websocket.Conn) {
			c, err := net.DialTimeout("tcp", addr(port), 3*time.Second)
			if err == nil {
				pipe(c, ws)
			}
		}))
	}
	log.Fatal(http.ListenAndServe(":8950", nil))
}
