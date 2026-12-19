package main

import (
	"os"
	"testing"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
)

func TestComponents(t *testing.T) {
	raw, err := os.ReadFile("../../deploy/server.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	all, err := components(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || all["web"].Server != all["registry"].Listen || all["web"].Node != "web" || all["store"].Storage.Type != "file" || len(all["registry"].Archives) != 0 {
		t.Fatal("inconsistent example")
	}
	cfg, err := components([]byte("registry:\n  mysql:\n    tls: false\n    passwordEnv: DB_PASSWORD\n"))
	if err != nil {
		t.Fatal(err)
	}
	c := cfg["registry"]
	if len(cfg) != 1 || c.Namespace != "default" || c.MySQL == nil || c.MySQL.TLS == nil || *c.MySQL.TLS || c.MySQL.PasswordEnv != "DB_PASSWORD" {
		t.Fatal("registry or MySQL configuration changed")
	}
}

func TestBadComponents(t *testing.T) {
	for _, input := range []string{
		"{}", "web:", "registry:", "server: {listen: localhost:8080}",
		"registry: {mysql: {cluster: old}}", "registry: {mysql: {generation: 3}}", "registry: {mysql.tls: false}", "registry: {mysql: {tll: false}}", "registry: {mysql: {tls: 'false'}}",
		"store: {mysql: null, storage: {type: s3}}",
		"store: {redis: null, storage: {type: s3}}",
		"store: {redis: {address: localhost:6379}, storage: {type: file}}",
		"store: {redis: {address: localhost:6379}, mysql: {}, storage: {type: s3}}",
		"registry: {redis: {address: localhost:6379}}",
		"store: {mysql: {tls: false}, storage: {type: file}}",
		"store: {mysql: {tls: false}, storage: {type: memory}}",
		"registry: {storage: {type: memory}}", "web: {server: localhost:8080, sessions: {}}",
		"registry: {}\nregistry: {}",
		"registry: {auth: {mode: none}}",
		"store: {auth: {mode: none}, storage: {type: memory}}",
		"registry: {}\n---\nstore: {storage: {type: memory}}",
	} {
		if _, err := components([]byte(input)); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}

func TestStoreMySQLComponents(t *testing.T) {
	const store = `store:
  storage: {type: s3, endpoint: objects.internal, bucket: sessions}
  mysql:
    address: index.internal:3306
    database: sessions
    user: writer
    passwordEnv: STORE_PASS
    tls: false
`
	for _, extra := range []string{"", `registry:
  mysql: {address: db.internal:3306, tls: true}
`} {
		cfg, err := components([]byte(extra + store))
		if err != nil {
			t.Fatal(err)
		}
		db := cfg["store"].MySQL
		if db == nil || db.Address != "index.internal:3306" || db.PasswordEnv != "STORE_PASS" || db.TLS == nil || *db.TLS {
			t.Fatal("incorrect Store connection")
		}
		if extra == "" && len(cfg) != 1 {
			t.Fatal("unexpected services")
		}
		if extra != "" {
			reg := cfg["registry"].MySQL
			if reg == nil || reg.TLS == nil || !*reg.TLS || reg.Address == db.Address {
				t.Fatal("registry connection changed")
			}
		}
	}
}

func TestAuthenticationDefaults(t *testing.T) {
	parts, err := components([]byte("registry: {}\nweb: {server: 'localhost:8080'}\nstore: {storage: {type: memory}}"))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range parts {
		if !c.Auth.None() {
			t.Fatalf("%s requires credentials", name)
		}
	}
	for _, mode := range []string{"daemon", "store", "server", "web"} {
		var cfg api.Config
		if err := decodeConfig(mode, []byte(`{}`), &cfg); err != nil || !cfg.Auth.None() {
			t.Fatalf("%s: %v, %v", mode, cfg.Auth, err)
		}
		for _, raw := range []string{`{"auth":{"mode":"mtls"}}`, `{"auth":{"mode":"typo"}}`, `{"ca":"missing"}`, `{"nodes":{"alice":"demo"}}`, `{"key":"missing"}`, `{"cert":"missing"}`, `{"auth":null}`, `{"auth":{"mode":""}}`} {
			var c api.Config
			if err := decodeConfig(mode, []byte(raw), &c); err != nil {
				continue
			}
			if err := identity.Validate(c); err == nil {
				t.Fatalf("%s: accepted %s", mode, raw)
			}
		}
	}
}

func TestMinimalServices(t *testing.T) {
	all, err := components([]byte(allComponents))
	if err != nil || len(all) != 3 || all["registry"].Catalog != "./catalog.json" || all["web"].Server != "127.0.0.1:8080" || all["store"].Storage.Path != "./sessions" {
		t.Fatal(all, err)
	}
	for _, name := range []string{"registry", "store", "web"} {
		cfg, e := components([]byte(name + ": {}"))
		if e != nil || len(cfg) != 1 {
			t.Fatal(name, cfg, e)
		}
	}
	cfg, e := components([]byte("web: {}\nregistry: {listen: '127.0.0.1:9999', namespace: demo}"))
	if e != nil || cfg["web"].Server != "127.0.0.1:9999" || cfg["web"].Namespace != "demo" {
		t.Fatal(cfg, e)
	}
	if e = selfTest(); e != nil {
		t.Fatal(e)
	}
}
