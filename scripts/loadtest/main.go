// Command loadtest exercises an isolated pair of loopback Bard registries.
// It owns the "load" namespace and checks every last acknowledged node value.
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var urls = []string{"http://127.0.0.1:28600", "http://127.0.0.1:28604"}
var client = &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{MaxIdleConnsPerHost: 256}}
var size = flag.Int("nodes", 128, "single-session publishers")
var duration = flag.Duration("duration", 6*time.Second, "measurement time per phase")
var concurrency = flag.Int("workers", 32, "closed-loop workers")
var phases = flag.String("phases", "register,delta,renew,full,cached,related,probe,mixed", "comma-separated workloads")

type node struct {
	id      string
	stamp   int64
	count   int
	last    api.Registration
	related string
}
type view struct {
	Version   string
	Unchanged bool
	Sessions  map[string]struct{ Count int }
}

func request(base, id, path, body string) ([]byte, error) {
	r, err := http.NewRequest("POST", base+path, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Bard-Node", id)
	r.Header.Set("Bard-Namespace", "load")
	r.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(r)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s %s", resp.Status, bytes.TrimSpace(data))
	}
	return data, nil
}

func (n *node) call(base, op string, version *string) (int, error) {
	var body, path string
	stamp := n.stamp
	var next api.Registration
	switch op {
	case "register", "delta":
		stamp = max(stamp+1, time.Now().UnixMicro())
		id := n.id + "/work"
		next = api.Registration{Address: "127.0.0.1:19000", Stamp: stamp, Sessions: map[string]api.Meta{id: {
			Harness: "pi", Provider: "pi", Count: n.count + 1, Version: fmt.Sprintf("%064x", stamp), Description: "inventory approval", Metadata: api.Metadata{"group": "test"}, StartedAt: time.Now().Unix(),
		}}}
		var payload any = next
		path = "/register"
		if op == "delta" {
			delta, ok := api.DiffRegistration(n.last, next)
			if !ok {
				return 0, fmt.Errorf("cannot compute delta")
			}
			payload = delta
			path = "/register/delta"
		}
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, err
		}
		body = string(raw)
	case "related", "probe":
		path = "/topology/related"
		version = &n.related
		if op == "probe" {
			path += "?since=" + n.related
		}
	case "renew":
		path = fmt.Sprintf("/renew?stamp=%d", stamp)
	case "full":
		path = "/topology"
	case "cached":
		path = "/topology?since=" + *version
	default:
		log.Fatal("unknown workload")
	}
	data, err := request(base, n.id, path, body)
	if err != nil {
		return 0, err
	}
	if op == "register" || op == "delta" || op == "renew" {
		if string(data) != "true\n" {
			return 0, fmt.Errorf("invalid ack")
		}
		if op == "register" || op == "delta" {
			n.last = next
			n.stamp = stamp
			n.count++
		}
	} else {
		var result struct {
			Version   string
			Unchanged bool
		}
		if json.Unmarshal(data, &result) != nil || result.Version == "" || result.Unchanged && result.Version != *version {
			return 0, fmt.Errorf("invalid topology")
		}
		*version = result.Version
	}
	return len(data), nil
}

func converge(nodes []node) (string, int64) {
	start := time.Now()
	var state string
	for time.Since(start) < 20*time.Second {
		var first []byte
		var version string
		good := true
		for _, base := range urls {
			data, err := request(base, nodes[0].id, "/topology", "")
			var v view
			if err != nil || json.Unmarshal(data, &v) != nil || v.Version == "" || len(v.Sessions) != len(nodes) {
				good = false
				state = fmt.Sprintf("%s: %v, sessions=%d", base, err, len(v.Sessions))
				break
			}
			if first != nil && !bytes.Equal(first, data) {
				good = false
				state = "different replica responses"
				break
			}
			first = data
			version = v.Version
			for _, n := range nodes {
				if v.Sessions[n.id+"/work"].Count != n.count {
					good = false
					state = "incorrect last value for " + n.id
					break
				}
			}
			resp, err := client.Get(base + "/syncz")
			if err != nil {
				good = false
				state = err.Error()
				break
			}
			var syncState struct {
				Synchronized bool
				Pending      int
			}
			err = json.NewDecoder(resp.Body).Decode(&syncState)
			resp.Body.Close()
			if err != nil || !syncState.Synchronized || syncState.Pending != 0 {
				good = false
				state = fmt.Sprint(syncState)
				break
			}
		}
		if good {
			return version, time.Since(start).Milliseconds()
		}
		time.Sleep(50 * time.Millisecond)
	}
	log.Fatal("failed to converge: ", state)
	return "", 0
}

type sample struct {
	micros     []int
	bad        int
	bytes      int64
	firstError string
}

func main() {
	flag.Parse()
	if *size < *concurrency || *concurrency < 1 || *duration <= 0 || *duration > 30*time.Second {
		log.Fatal("invalid parameters")
	}
	nodes := make([]node, *size)
	for i := range nodes {
		nodes[i].id = fmt.Sprintf("load%d", i)
	}
	for _, phase := range strings.Split(*phases, ",") {
		// Refresh all leases outside each measurement interval.
		for i := range nodes {
			if _, err := nodes[i].call(urls[i%2], "register", nil); err != nil {
				log.Fatal(err)
			}
		}
		version, _ := converge(nodes)
		samples := make([]sample, *concurrency)
		var wg sync.WaitGroup
		start := time.Now()
		end := start.Add(*duration)
		for i := range samples {
			wg.Add(1)
			go func() {
				defer wg.Done()
				s := &samples[i]
				v := version
				next := i
				for j := i; time.Now().Before(end); j++ {
					op := phase
					if phase == "mixed" {
						op = []string{"register", "renew", "renew", "full", "cached", "cached", "cached", "cached", "cached", "cached"}[j%10]
					}
					t := time.Now()
					b, err := nodes[next].call(urls[next%2], op, &v)
					us := int(time.Since(t).Microseconds())
					if err != nil {
						if s.bad == 0 {
							s.firstError = err.Error()
						}
						s.bad++
					} else {
						s.micros = append(s.micros, us)
						s.bytes += int64(b)
					}
					next += *concurrency
					if next >= len(nodes) {
						next = i
					}
				}
			}()
		}
		wg.Wait()
		elapsed := time.Since(start)
		_, lag := converge(nodes)
		var all []int
		bad := 0
		var total int64
		for _, s := range samples {
			all = append(all, s.micros...)
			total += s.bytes
			if s.bad > 0 && bad == 0 {
				log.Print(s.firstError)
			}
			bad += s.bad
		}
		if len(all) == 0 {
			log.Fatal("no successful requests")
		}
		sort.Ints(all)
		p := func(q int) float64 { return float64(all[(len(all)-1)*q/100]) / 1000 }
		json.NewEncoder(os.Stdout).Encode(map[string]any{"phase": phase, "workers": *concurrency, "nodes": len(nodes), "ok": len(all), "errors": bad, "seconds": elapsed.Seconds(), "success_rps": float64(len(all)) / elapsed.Seconds(), "p50_ms": p(50), "p95_ms": p(95), "p99_ms": p(99), "max_ms": p(100), "mean_body_bytes": total / int64(len(all)), "drain_and_converge_ms": lag})
		if bad > 0 {
			os.Exit(1)
		}
	}
}
