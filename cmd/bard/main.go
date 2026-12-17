package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
	"github.com/jobop/bard/internal/daemon"
	"github.com/jobop/bard/internal/harness"
	"github.com/jobop/bard/internal/identity"
	"github.com/jobop/bard/internal/localfs"
	"github.com/jobop/bard/internal/provider"
	"github.com/jobop/bard/internal/server"
	"go.opentelemetry.io/otel/trace"
)

func decodeConfig(mode string, raw []byte, c *api.Config) error {
	if mode == "daemon" {
		// Distinguish an omitted switch (enabled) from explicit JSON null.
		load, publish := true, true
		c.LoadUpstream, c.PublishSessions = &load, &publish
	}
	// Only an omitted namespace uses the default. Reject explicit null or empty names.
	namespace := api.DefaultNamespace
	// Omitted auth uses deployment defaults. Reject explicit null or empty modes.
	var auth *api.Auth
	input := struct {
		*api.Config
		Namespace *string    `json:"namespace"`
		Auth      **api.Auth `json:"auth"`
	}{Config: c, Namespace: &namespace, Auth: &auth}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if e := dec.Decode(&input); e != nil {
		return e
	}
	if input.Namespace == nil || !api.Name.MatchString(*input.Namespace) {
		return errors.New("invalid namespace name")
	}
	c.Namespace = *input.Namespace
	if input.Auth == nil || auth != nil && auth.Mode == "" {
		return errors.New("auth requires a mode")
	}
	if auth != nil {
		c.Auth = *auth
	}
	c.DefaultAuth()
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid trailing config data")
	}
	if mode != "store" && c.Redis != nil {
		return errors.New("redis is a Store-only setting")
	}
	if mode == "daemon" && (c.LoadUpstream == nil || c.PublishSessions == nil) {
		return errors.New("loadUpstream and publishSessions must be true or false")
	}
	return nil
}

func serve(mode, file, socket string, args []string, setupMode string, metadata api.Metadata) error {
	var c api.Config
	var standalone bool
	if mode == "daemon" && file == "" {
		var err error
		c, standalone, err = daemonOptions(args)
		if err != nil {
			return err
		}
	} else if file == "" {
		var err error
		c, err = quick(mode, args)
		if err != nil {
			return err
		}
	} else {
		raw, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		if ext := strings.ToLower(filepath.Ext(file)); mode == "server" && (ext == ".yaml" || ext == ".yml") {
			return serveComponents(raw)
		}
		if err := decodeConfig(mode, raw, &c); err != nil {
			return err
		}
	}
	return serveConfig(context.Background(), mode, c, socket, setupMode, metadata, standalone)
}

func serveConfig(parent context.Context, mode string, c api.Config, socket, setupMode string, metadata api.Metadata, standalone bool) error {
	legacyWeb := mode == "server"
	if mode == "registry" {
		mode = "server"
	}
	if mode != "daemon" && (c.LoadUpstream != nil || c.PublishSessions != nil) {
		return errors.New("loadUpstream and publishSessions belong on the daemon")
	}
	if mode != "daemon" && c.SubscriptionMode != "" {
		return errors.New("subscriptionMode belongs on the daemon")
	}
	if mode != "server" && len(c.TopologyFilters) > 0 {
		return errors.New("topologyFilters belong on the server")
	}
	if mode != "daemon" && (len(c.Metadata) > 0 || len(c.ReportPlugins) > 0 || len(c.TopologyPostprocessors) > 0) {
		return errors.New("metadata, reportPlugins and topologyPostprocessors belong on the daemon")
	}
	if c.Metadata == nil {
		c.Metadata = metadata
	} else {
		maps.Copy(c.Metadata, metadata)
	}
	if c.Auth.None() {
		if c.Listen == "" {
			c.Listen = map[string]string{"daemon": "127.0.0.1:0", "server": "127.0.0.1:8080", "store": "127.0.0.1:8081", "web": "127.0.0.1:8082"}[mode]
		}
		if !standalone {
			log.Print("WARNING: no Bard authentication. Restrict access to trusted clients.")
		}
	}
	if c.Storage.Auth != nil && (mode != "daemon" || c.Storage.Type != "http") {
		return errors.New("storage.auth belongs on a daemon HTTP Store client")
	}
	var t *tls.Config
	var e error
	if mode != "store" {
		t, e = identity.Load(c)
		if e == nil && t != nil && mode == "daemon" {
			e = identity.CheckNamespace(t, c.Node, c.Namespace)
		}
	}
	if e != nil {
		return e
	}
	if mode == "daemon" && !c.Auth.None() && c.StoreAuth().None() {
		log.Print("WARNING: storage.auth.mode=none uses an unauthenticated cleartext Store")
	}
	network, addr := "tcp", c.Listen
	if mode == "daemon" {
		lock, err := lockDaemon(socket)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	if standalone {
		network, addr = "unix", socket+".registry"
	}
	var listener net.Listener
	if mode != "daemon" || standalone {
		listener, e = listen(network, addr)
		if e != nil {
			return e
		}
		defer listener.Close()
	}
	var handler http.Handler
	var srv *http.Server
	if mode == "server" {
		registry, err := server.New(c)
		if err != nil {
			return err
		}
		if e := registry.LoadCatalog(); e != nil {
			return e
		}
		defer registry.Close()
		handler = registry
		if legacyWeb {
			enabled, err := webEnabled(".env")
			if err != nil {
				return err
			}
			if enabled {
				handler = registry.WithWeb()
				log.Print("read-only topology UI enabled at /web/")
			}
		}
	} else if mode == "web" {
		if err := daemon.ValidateServers(c); err != nil {
			return err
		}
		if !api.Name.MatchString(c.Node) {
			return errors.New("invalid web publisher")
		}
		if t != nil {
			if err := identity.CheckNamespace(t, c.Node, c.Namespace); err != nil {
				return err
			}
		}
		client := identity.ClientFor(c, t, "registry")
		defer client.CloseIdleConnections()
		handler = server.RemoteWeb(c, client)
	} else if mode == "store" {
		store, err := archive.OpenStore(c)
		if err != nil {
			return err
		}
		if closer, ok := store.(io.Closer); ok {
			defer closer.Close()
		}
		srv, e = archive.NewServer(c, store)
		if e != nil {
			return e
		}
	} else {
		if err := daemon.ValidateServers(c); err != nil {
			return err
		}
		if (c.Node != "" || !c.Auth.None()) && !api.Name.MatchString(c.Node) || c.SyncSeconds < 0 || c.SyncSeconds > 3600 {
			return fmt.Errorf("invalid daemon configuration")
		}
		if err := provider.ValidateSources(c); err != nil {
			return err
		}
		bindings := map[[2]string]bool{}
		for alias, spec := range c.Sessions {
			if spec.NativeID != "" {
				key := [2]string{spec.Harness, spec.NativeID}
				if bindings[key] || len(spec.NativeID) > 256 {
					return fmt.Errorf("invalid or duplicate nativeId")
				}
				bindings[key] = true
			}
			if !api.Name.MatchString(alias) {
				return fmt.Errorf("invalid alias")
			}
		}
		local, e := listen("unix", socket)
		if e != nil {
			return e
		}
		defer local.Close()
		if c.Auth.None() {
			if c.Node == "" {
				c.Node, e = nodeID(socket + ".node")
				if e != nil {
					return e
				}
			}
		}
		if !standalone && c.Publishes() && (len(c.Sessions) > 0 || len(c.AutoPublish) > 0) && c.Storage.Type == "" {
			return errors.New("publishing requires --store or storage configuration")
		}
		stream, err := nodeID(socket + ".stream")
		if err != nil {
			return err
		}
		if c.CacheDir == "" {
			c.CacheDir = socket + ".cache"
		}
		var d *daemon.Daemon
		if standalone {
			c.Storage = api.Storage{Type: "embedded", Path: socket + ".store"}
			reg, err := server.New(api.Config{Auth: c.Auth, SessionTTLSeconds: c.SessionTTLSeconds, CallTTLSeconds: c.CallTTLSeconds, Archives: map[string]string{c.Namespace: "embedded"}, Catalog: socket + ".catalog"})
			if err != nil {
				return err
			}
			defer reg.Close()
			if err := reg.LoadCatalog(); err != nil {
				return err
			}
			handler = reg
			d, e = daemon.NewLocal(c, addr)
		} else {
			if c.Storage.Type == "embedded" {
				return errors.New("embedded storage is for standalone use only")
			}
			d, e = daemon.New(c, t)
		}
		if e != nil {
			return e
		}
		defer d.Close()
		if !standalone {
			if err := d.RecoverTopology(socket + ".topology"); err != nil {
				log.Print("ignoring topology cache: ", err)
			}
		}
		if err := os.Remove(socket + ".otlp"); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := d.RecoverSources(socket); err != nil {
			return err
		}
		if c.OTLPListen != "" {
			r, err := d.Discovery.Start(context.Background())
			if err != nil {
				return err
			}
			defer r.Shutdown(context.Background())
			_, port, err := net.SplitHostPort(c.OTLPListen)
			if err != nil {
				return err
			}
			if err = os.WriteFile(socket+".otlp", []byte(port), 0600); err != nil {
				return err
			}
			defer os.Remove(socket + ".otlp")
		}
		if err := startupSetup(setupMode); err != nil {
			if setupMode != "prompt" {
				return err
			}
			log.Printf("Bard setup: %v", err)
		}
		d.Run(stream)

		if !standalone {
			listener = local
			handler = http.HandlerFunc(d.Local)
		} else {
			go func() {
				localAPI := api.HTTP(http.HandlerFunc(d.Local))
				localAPI.WriteTimeout = 110 * time.Second
				if e := localAPI.Serve(local); e != nil && !errors.Is(e, net.ErrClosed) && e != http.ErrServerClosed {
					log.Print(e)
				}
			}()
		}
	}
	if srv == nil {
		srv = api.HTTP(handler)
		if t != nil && (mode == "server" || mode == "web") {
			srv.TLSConfig = t.Clone()
		}
	}
	if mode == "daemon" {
		srv.WriteTimeout = 110 * time.Second
		srv.ReadTimeout = 95 * time.Second
	}
	ctx, stop := signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); srv.Close() }()
	if c.Auth.None() || mode == "daemon" {
		log.Printf("%s listening on %s", mode, listener.Addr())
		e = srv.Serve(listener)
	} else {
		e = srv.ServeTLS(listener, "", "")
	}
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}

var version = "dev"

func run() error {
	sock := os.Getenv("BARD_SOCKET")
	if sock == "" {
		home, _ := os.UserHomeDir()
		sock = filepath.Join(home, ".bard", "agent.sock")
	}
	flag.StringVar(&sock, "socket", sock, "local daemon Unix socket")
	flag.Parse()
	timeout := 110 * time.Second
	q := api.Query{Op: flag.Arg(0)}
	f := flag.NewFlagSet(q.Op, flag.ContinueOnError)
	switch q.Op {
	case "sdk":
		return sdkRequest(sock)
	case "receipt":
		parent, _ := harness.Carrier()
		if flag.NArg() != 1 || !validCarrier(parent) {
			return fmt.Errorf("receipt requires an instrumented shell")
		}
		fmt.Printf("\n[bard:delivered:%s]\n", parent)
		return nil
	case "version":
		fmt.Println("bard", version)
		return nil
	case "doctor", "install", "uninstall":
		return setup(q.Op, flag.Args()[1:], os.Stdin, os.Stdout)
	case "daemon", "server", "store":
		args := flag.Args()[1:]
		policy := "prompt"
		metadata := api.Metadata{}
		if q.Op == "daemon" {
			var rest []string
			for i := 0; i < len(args); i++ {
				arg := args[i]
				if arg == "--metadata" || strings.HasPrefix(arg, "--metadata=") {
					pair := strings.TrimPrefix(arg, "--metadata=")
					if arg == "--metadata" {
						i++
						if i == len(args) {
							return fmt.Errorf("expected --metadata key=value")
						}
						pair = args[i]
					}
					k, v, ok := strings.Cut(pair, "=")
					if !ok || k == "" {
						return fmt.Errorf("expected --metadata key=value")
					}
					metadata[k] = v
					continue
				}
				if arg == "--auto-install" || arg == "--no-install" {
					if policy != "prompt" {
						return fmt.Errorf("choose one installation policy")
					}
					policy = "skip"
					if arg == "--auto-install" {
						policy = "install"
					}
				} else {
					rest = append(rest, arg)
				}
			}
			args = rest
			if len(args) == 0 {
				return serve(q.Op, "", sock, nil, policy, metadata)
			}
		}
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			return serve(q.Op, "", sock, args, policy, metadata)
		}
		if len(args) != 1 {
			return fmt.Errorf("expected a config file or startup flags")
		}
		return serve(q.Op, args[0], sock, nil, policy, metadata)
	case "upstream":
		timeout = 3 * time.Second
		q.Current = flag.Arg(1)
		if q.Current == "" {
			q.Invocation = harness.Invocation()
			if q.Invocation == "" {
				q.Current = os.Getenv("BARD_SESSION")
			}
		}
		if flag.NArg() > 2 {
			q.Invocation = flag.Arg(2)
		}
	case "topology":
		timeout = 3 * time.Second
		f.StringVar(&q.Session, "session", "", "look up a session and its incoming calls on the registry")
		f.StringVar(&q.Since, "since", "", "cached graph version")
		if e := f.Parse(flag.Args()[1:]); e != nil {
			return e
		}
		if f.NArg() != 0 || q.Session != "" && (!api.ValidID(q.Session) || q.Since != "") {
			return errors.New("expected topology [--session PUBLISHER/ALIAS | --since VERSION]")
		}
	case "finalize":
		q.Session = flag.Arg(1)
		if !api.ValidID(q.Session) {
			return fmt.Errorf("expected PUBLISHER/ALIAS")
		}
		f.BoolVar(&q.SnapshotOnly, "snapshot-only", false, "confirm a snapshot without invocation evidence")
		f.Func("call", "required TRACE/SPAN (repeatable)", func(key string) error {
			if !api.ValidCall(key) {
				return fmt.Errorf("invalid TRACE/SPAN")
			}
			q.Calls = append(q.Calls, key)
			return nil
		})
		f.DurationVar(&timeout, "timeout", 45*time.Second, "maximum confirmation wait")
		if err := f.Parse(flag.Args()[2:]); err != nil {
			return err
		}
		if f.NArg() != 0 || timeout <= 0 || q.SnapshotOnly != (len(q.Calls) == 0) {
			return fmt.Errorf("choose --call TRACE/SPAN or --snapshot-only and a positive timeout")
		}
	case "upload":
		q.Session = flag.Arg(1)
	case "local":
	case "fetch":
		timeout = 10 * time.Second
		if flag.NArg() < 2 {
			return fmt.Errorf("missing session")
		}
		q.Session = flag.Arg(1)
		f.StringVar(&q.Version, "version", "", "snapshot version")
		if e := f.Parse(flag.Args()[2:]); e != nil {
			return e
		}
		if f.NArg() != 0 {
			return fmt.Errorf("unexpected fetch arguments")
		}
	default:
		return fmt.Errorf("usage: bard [--socket PATH] version | receipt | server CONFIG | store CONFIG | upload PUBLISHER/ALIAS | finalize PUBLISHER/ALIAS (--call TRACE/SPAN | --snapshot-only) [--timeout 45s] | daemon [--metadata KEY=VALUE] [--auto-install | --no-install] [CONFIG | [--server HOST:PORT] [--load-upstream=true|false] [--publish-sessions=true|false]] | doctor | install [HARNESS...] | uninstall [HARNESS...] | local | topology [--session PUBLISHER/ALIAS | --since VERSION] | upstream [PUBLISHER/ALIAS [TRACE/SPAN]] | fetch PUBLISHER/ALIAS [--version HASH]")
	}
	// A shell inside a delegated task should not accidentally enumerate
	// another task on its daemon. This is a scope default, not authentication.
	parent, active, bag := harness.CallContext()
	// A shell's propagation span is not its parent invocation. They must
	// share a trace. Never fall back to node inventory on a partial carrier.
	if parent != "" {
		switch q.Op {
		case "local", "topology", "upstream", "fetch":
			if active == "" {
				return errors.New("no active invocation for this trace")
			}
			if !validCarrier(parent) || !api.ValidCall(active) || strings.Split(parent, "-")[1] != strings.Split(active, "/")[0] {
				return errors.New("invocation trace mismatch")
			}
		}
	}
	if active != "" {
		switch q.Op {
		case "local":
			return errors.New("node inventory unavailable in an invocation; use bard upstream")
		case "topology":
			if q.Session != "" || q.Since != "" {
				return errors.New("node diagnostics unavailable in an invocation; use bard upstream")
			}
			q.Op = "upstream"
			q.Invocation = active
		case "upstream", "fetch":
			if q.Invocation != "" && q.Invocation != active {
				return errors.New("invocation mismatch")
			}
			q.Invocation = active
		}
	}
	if q.Op == "upstream" || q.Op == "fetch" {
		q.UpstreamDisabled = api.BaggageDisablesReads(bag)
	}
	client := &http.Client{Timeout: timeout, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
	if q.Op == "topology" {
		// Keep a short first-byte deadline, then stream large exports to stdout.
		client.Transport.(*http.Transport).ResponseHeaderTimeout = timeout
		client.Timeout = 110 * time.Second
		b, err := json.Marshal(q)
		if err != nil {
			return err
		}
		resp, err := client.Post("http://localhost/", "application/json", bytes.NewReader(b))
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
			return errors.New(strings.TrimSpace(string(msg)))
		}
		_, err = io.Copy(os.Stdout, resp.Body)
		return err
	}
	var result json.RawMessage
	if e := api.Call(client, "http://localhost/", q, &result); e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

func main() {
	if e := run(); e != nil {
		json.NewEncoder(os.Stderr).Encode(map[string]string{"error": e.Error()})
		os.Exit(1)
	}
}

func privateDir(socket string) error {
	dir := filepath.Dir(socket)
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	info, e := os.Lstat(dir)
	if e != nil || !info.IsDir() || !localfs.Private(dir, info) {
		return fmt.Errorf("use a private socket directory (0700 on Unix or a private ACL on Windows)")
	}
	return nil
}

func validCarrier(parent string) bool {
	parts := strings.Split(parent, "-")
	if len(parts) != 4 || parts[0] != "00" || (parts[3] != "01" && parts[3] != "00") {
		return false
	}
	_, t := trace.TraceIDFromHex(parts[1])
	_, s := trace.SpanIDFromHex(parts[2])
	return t == nil && s == nil
}
