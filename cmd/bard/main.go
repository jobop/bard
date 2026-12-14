package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
	"github.com/jobop/bard/internal/daemon"
	"github.com/jobop/bard/internal/identity"
	"github.com/jobop/bard/internal/provider"
	"github.com/jobop/bard/internal/server"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

func serve(mode, file, socket string) error {
	raw, e := os.ReadFile(file)
	if e != nil {
		return e
	}
	var c api.Config
	dec := json.NewDecoder(bytes.NewReader(raw))
	if mode == "server" {
		dec.DisallowUnknownFields()
	}
	if e = dec.Decode(&c); e != nil {
		return e
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid trailing config data")
	}
	t, e := identity.Load(c)
	if e != nil {
		return e
	}
	listener, e := net.Listen("tcp", c.Listen)
	if e != nil {
		return e
	}
	defer listener.Close()
	var handler http.Handler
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
	} else if mode == "archive" {
		if !api.Name.MatchString(c.Topic) {
			return fmt.Errorf("invalid archive topic")
		}
		store, err := archive.Open(c.Storage)
		if err != nil {
			return err
		}
		handler = archive.Service{Topic: c.Topic, Store: store}
	} else {
		if err := daemon.ValidateServers(c); err != nil {
			return err
		}
		if !api.Name.MatchString(c.Node) || !api.Name.MatchString(c.Topic) || c.SyncSeconds < 0 || c.SyncSeconds > 3600 {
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
		dir := filepath.Dir(socket)
		if e = os.MkdirAll(dir, 0700); e != nil {
			return e
		}
		info, e := os.Stat(dir)
		if e != nil || info.Mode().Perm()&077 != 0 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
			return fmt.Errorf("use a private socket directory (0700)")
		}
		local, e := net.Listen("unix", socket)
		if e != nil {
			return e
		}
		defer local.Close()
		if c.CacheDir == "" {
			c.CacheDir = socket + ".cache"
		}
		d := daemon.New(c, t)
		if c.OTLPListen != "" {
			r, err := d.Discovery.Start(context.Background())
			if err != nil {
				return err
			}
			defer r.Shutdown(context.Background())
		}
		d.Run()
		handler = http.HandlerFunc(d.Remote)
		go func() {
			localAPI := api.HTTP(http.HandlerFunc(d.Local))
			localAPI.WriteTimeout = 110 * time.Second
			if e := localAPI.Serve(local); e != nil && !errors.Is(e, net.ErrClosed) && e != http.ErrServerClosed {
				log.Print(e)
			}
		}()
	}
	srv := api.HTTP(handler)
	srv.TLSConfig = t.Clone()
	if mode == "archive" || mode == "daemon" {
		srv.WriteTimeout = 110 * time.Second
		srv.ReadTimeout = 95 * time.Second
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); srv.Close() }()
	e = srv.ServeTLS(listener, "", "")
	if e == http.ErrServerClosed {
		return nil
	}
	return e
}
func run() error {
	sock := os.Getenv("BARD_SOCKET")
	if sock == "" {
		home, _ := os.UserHomeDir()
		sock = filepath.Join(home, ".bard", "agent.sock")
	}
	flag.StringVar(&sock, "socket", sock, "local daemon Unix socket")
	flag.Parse()
	q := api.Query{Op: flag.Arg(0)}
	f := flag.NewFlagSet(q.Op, flag.ContinueOnError)
	switch q.Op {
	case "daemon", "server", "archive":
		return serve(q.Op, flag.Arg(1), sock)
	case "upstream":
		q.Current = flag.Arg(1)
		if q.Current == "" {
			q.Invocation = os.Getenv("DSH_BARD_INVOCATION")
			if q.Invocation == "" {
				q.Invocation = os.Getenv("BARD_INVOCATION")
			}
			if q.Invocation == "" {
				q.Current = os.Getenv("BARD_SESSION")
			}
		}
		if flag.NArg() > 2 {
			q.Invocation = flag.Arg(2)
		}
	case "topology":
		f.StringVar(&q.Since, "since", "", "cached graph version")
		if e := f.Parse(flag.Args()[1:]); e != nil {
			return e
		}
	case "upload":
		q.Session = flag.Arg(1)
	case "local":
	case "fetch":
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
		return fmt.Errorf("usage: bard [--socket PATH] server CONFIG | archive CONFIG | upload NODE/ALIAS | daemon CONFIG | local | topology | upstream [NODE/ALIAS [TRACE/SPAN]] | fetch NODE/ALIAS [--version HASH]")
	}
	client := &http.Client{Timeout: 110 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", sock)
	}}}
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
