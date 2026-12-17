package main

import (
	"os"
	"testing"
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
	if len(all) != 3 || all["web"].Server != all["registry"].Listen || all["web"].Node != "web" || all["store"].Storage.Type != "file" || all["registry"].Archives["default"] != all["store"].Listen {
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
		"{}", "web:", "registry: {}", "server: {listen: localhost:8080}", "web: {listen: localhost:8082}",
		"registry: {mysql.tls: false}", "registry: {mysql: {tll: false}}", "registry: {mysql: {tls: 'false'}}",
		"store: {mysql: {tls: false}}", "registry: {storage: {type: memory}}", "web: {server: localhost:8080, sessions: {}}",
		"registry: {auth: {mode: none}}\nregistry: {auth: {mode: none}}",
		"registry: {auth: {mode: none}}\n---\nstore: {storage: {type: memory}}",
	} {
		if _, err := components([]byte(input)); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
