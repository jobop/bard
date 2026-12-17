// Package mysqlconn shares MySQL transport settings between Bard Server and
// applications that implement their own MySQL-backed Session Store.
package mysqlconn

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"
)

// Config selects an absolute Unix socket or a TCP host:port. TCP verifies
// certificates by default. Only an explicit false permits unencrypted TCP.
type Config struct {
	Address     string `json:"address,omitempty"`
	Socket      string `json:"socket,omitempty"`
	Database    string `json:"database"`
	User        string `json:"user"`
	PasswordEnv string `json:"passwordEnv,omitempty"`
	CA          string `json:"ca,omitempty"`
	TLS         *bool  `json:"tls,omitempty"`
}

// DriverConfig returns a fresh configuration for mysql.NewConnector.
// It contains the resolved password. Do not log it or convert it to a DSN,
// which cannot preserve the in-memory TLS configuration.
func (c Config) DriverConfig() (*mysql.Config, error) {
	if c.Database == "" || c.User == "" {
		return nil, errors.New("mysql requires database and user")
	}
	cfg := mysql.NewConfig()
	cfg.User = c.User
	cfg.DBName = c.Database
	cfg.Timeout = 2 * time.Second
	cfg.ReadTimeout = 4 * time.Second
	cfg.WriteTimeout = 4 * time.Second
	cfg.ClientFoundRows = true
	if c.PasswordEnv != "" {
		cfg.Passwd = os.Getenv(c.PasswordEnv)
		if cfg.Passwd == "" {
			return nil, errors.New("missing database password environment variable")
		}
	}
	if c.Socket != "" {
		if !filepath.IsAbs(c.Socket) || c.Address != "" {
			return nil, errors.New("provide one absolute socket or TCP address")
		}
		cfg.Net = "unix"
		cfg.Addr = c.Socket
	} else {
		host, port, e := net.SplitHostPort(c.Address)
		p, err := strconv.Atoi(port)
		if e != nil || host == "" || err != nil || p < 1 || p > 65535 {
			return nil, errors.New("invalid MySQL address")
		}
		cfg.Net = "tcp"
		cfg.Addr = c.Address
		if c.TLS != nil && !*c.TLS {
			if c.CA != "" {
				return nil, errors.New("remove mysql.ca when mysql.tls is false")
			}
			return cfg, nil
		}
		cfg.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
		if c.CA != "" {
			pem, e := os.ReadFile(c.CA)
			if e != nil {
				return nil, e
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(pem) {
				return nil, errors.New("invalid mysql CA")
			}
			cfg.TLS.RootCAs = roots
		}
	}
	return cfg, nil
}
