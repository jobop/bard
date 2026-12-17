package server

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestMySQLTransportPolicy(t *testing.T) {
	off := false
	if _, err := clientConfig(api.MySQL{Cluster: "tcp", Address: "localhost:3306", Database: "bard", User: "bard", CA: "cert.pem", TLS: &off}); err == nil {
		t.Fatal("conflicting CA and plaintext settings accepted")
	}
	for _, tc := range []struct {
		field  string
		secure bool
	}{
		{"", true}, {`,"tls":true`, true}, {`,"tls":false`, false},
	} {
		var opt api.MySQL
		if err := json.Unmarshal([]byte(`{"cluster":"test","address":"db.example:3306","database":"test","user":"bard"`+tc.field+"}"), &opt); err != nil {
			t.Fatal(err)
		}
		cfg, err := clientConfig(opt)
		if err != nil {
			t.Fatal(err)
		}
		if (cfg.TLS != nil) != tc.secure || cfg.AllowFallbackToPlaintext {
			t.Errorf("unexpected transport for %q", tc.field)
		}
		if cfg.TLS != nil && (cfg.TLS.MinVersion < tls.VersionTLS12 || cfg.TLS.ServerName != "db.example" || cfg.TLS.InsecureSkipVerify || cfg.TLS.RootCAs != nil) {
			t.Error("expected TLS with system roots and hostname verification")
		}
	}
}

// scripts/mysql-tcp-test.sh supplies a disposable MySQL instance on loopback.
func TestMySQLTCP(t *testing.T) {
	addr := os.Getenv("BARD_TEST_MYSQL_ADDR")
	if addr == "" {
		t.Skip("run scripts/mysql-tcp-test.sh")
	}
	ca := os.Getenv("BARD_TEST_MYSQL_CA")
	on, off := true, false
	for _, tc := range []struct {
		name   string
		tls    *bool
		ca     string
		reject bool
	}{
		{"default", nil, ca, false},
		{"explicit", &on, ca, false},
		{"plaintext", &off, "", false},
		{"untrusted", nil, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := api.MySQL{
				Cluster: "tcp", Address: addr, Database: "bard", User: "bard",
				PasswordEnv: "BARD_TEST_DB_PASSWORD", CA: tc.ca, TLS: tc.tls, StateDir: t.TempDir(),
			}
			s, err := New(api.Config{Auth: api.Auth{Mode: "none"}, MySQL: &c})
			if err != nil {
				t.Fatal(err)
			}
			err = s.LoadCatalog()
			if err == nil {
				defer s.Close()
			}
			if tc.reject {
				var unknown x509.UnknownAuthorityError
				if !errors.As(err, &unknown) {
					t.Fatalf("expected untrusted certificate, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var name, cipher string
			if err = s.shared.db.QueryRow("SHOW SESSION STATUS LIKE 'Ssl_cipher'").Scan(&name, &cipher); err != nil {
				t.Fatal(err)
			}
			if (cipher != "") != (tc.tls == nil || *tc.tls) {
				t.Fatalf("unexpected cipher %q", cipher)
			}
			t.Logf("Ssl_cipher=%q", cipher)
		})
	}
}
