package main

import (
	"context"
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
func sdkRequest(socket string) error {
	if parent, inv, _ := harness.CallContext(); parent != "" || inv != "" {
		return fmt.Errorf("SDK calls require a host integration")
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, Timeout: 105 * time.Second}
	resp, err := cl.Post("http://localhost/v1/sdk", "application/json", io.LimitReader(os.Stdin, 2*api.MaxFile))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("daemon: %s", strings.TrimSpace(string(msg)))
	}
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}
