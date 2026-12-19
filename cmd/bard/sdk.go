package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/harness"
)

// Only trusted host integrations should call this endpoint. Agent tools use
// the scope-enforcing upstream/fetch commands instead.
func sdkRequest(socket string, stream bool) error {
	if parent, inv, _ := harness.CallContext(); parent != "" || inv != "" {
		return fmt.Errorf("SDK calls require a host integration")
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: 105 * time.Second}
	if !stream {
		return forwardSDK(cl, os.Stdin, os.Stdout)
	}
	// Runtimes without Unix sockets use one local bridge per client.
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(nil, 2*api.MaxFile+1)
	enc := json.NewEncoder(os.Stdout)
	for scan.Scan() {
		var buf bytes.Buffer
		var reply struct {
			Error  string          `json:"error,omitempty"`
			Result json.RawMessage `json:"result,omitempty"`
		}
		if err := forwardSDK(cl, bytes.NewReader(scan.Bytes()), &buf); err != nil {
			reply.Error = err.Error()
		} else {
			reply.Result = buf.Bytes()
		}
		if err := enc.Encode(reply); err != nil {
			return err
		}
	}
	return scan.Err()
}

func forwardSDK(cl *http.Client, body io.Reader, dst io.Writer) error {
	resp, err := cl.Post("http://localhost/v1/sdk", "application/json", io.LimitReader(body, 2*api.MaxFile))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("daemon: %s", strings.TrimSpace(string(msg)))
	}
	_, err = io.Copy(dst, resp.Body)
	return err
}
