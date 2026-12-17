package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"

	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jobop/bard/internal/harness"
)

type Spec struct {
	Mode           string   `json:"mode,omitempty"`
	Metadata       Metadata `json:"metadata,omitempty"`
	Description    string   `json:"description,omitempty"`
	NativeID       string   `json:"nativeId,omitempty"`
	Native         bool
	Harness        string `json:"harness"`
	HarnessVersion string `json:"harnessVersion,omitempty"`
	Provider       string `json:"provider,omitempty"`
	Path           string
	Readers        []string
}
type Storage struct {
	Auth                           *StoreAuth `json:"auth,omitempty"`
	Path                           string     `json:"path,omitempty"`
	MaxBytes                       int64      `json:"maxBytes,omitempty"`
	MaxSessions                    int        `json:"maxSessions,omitempty"`
	Type, Endpoint, Bucket, Region string
	Insecure                       bool
}

// Redis coordinates fixed-key uploads by replicated HTTP Stores.
type Redis struct {
	Address, User, PasswordEnv, CA, StateDir string
	TLS                                      *bool
	MaxPending                               int
}

type MySQL struct {
	TLS                                                       *bool  `json:"tls,omitempty"`
	AuditSeconds                                              int    `json:"auditSeconds,omitempty"`
	StateDir                                                  string `json:"stateDir,omitempty"`
	MaxPending                                                int    `json:"maxPending,omitempty"`
	TombstoneRevisions                                        int64  `json:"tombstoneRevisions,omitempty"`
	Cluster, Address, Socket, Database, User, PasswordEnv, CA string
	Generation                                                uint64
}
type Source struct {
	JSONL       *harness.JSONL `json:"jsonl,omitempty"`
	Mode        string         `json:"mode,omitempty"`
	Metadata    Metadata       `json:"metadata,omitempty"`
	Description string         `json:"description,omitempty"`
	Path        string
	Readers     []string
	Native      bool
}
type Auth struct {
	Mode    string           `json:"mode"`
	Header  string           `json:"header,omitempty"`
	Clients []StorePrincipal `json:"clients,omitempty"`
}

// Configurations contain environment references, never resolved secrets.
type StoreCredential struct {
	TokenEnv    string `json:"tokenEnv,omitempty"`
	ValueEnv    string `json:"valueEnv,omitempty"`
	Username    string `json:"username,omitempty"`
	PasswordEnv string `json:"passwordEnv,omitempty"`
}

type StorePrincipal struct {
	Publisher string `json:"publisher"`
	StoreCredential
}

type StoreAuth struct {
	Mode   string `json:"mode"`
	Header string `json:"header,omitempty"`
	CA     string `json:"ca,omitempty"`
	Cert   string `json:"cert,omitempty"`
	Key    string `json:"key,omitempty"`
	StoreCredential
}

// DefaultAuth applies at configuration boundaries. Never downgrade an existing
// certificate or allowlist deployment, even if some TLS settings are missing.
func (c *Config) DefaultAuth() {
	if c.Auth.Mode != "" {
		return
	}
	c.Auth.Mode = "none"
	if c.Cert != "" || c.Key != "" || c.CA != "" || c.Nodes != nil {
		c.Auth.Mode = "mtls"
	}
}

func (c Config) StoreAuth() Auth {
	if c.Storage.Type == "http" && c.Storage.Auth != nil {
		return Auth{Mode: c.Storage.Auth.Mode}
	}
	return c.Auth
}

func (a Auth) None() bool { return a.Mode == "none" }
func (a Auth) Scheme() string {
	if a.None() {
		return "http://"
	}
	return "https://"
}

// Gateway clients can use ordinary HTTPS without a client certificate.
func (a Auth) RegistryURL(addr string) string {
	if a.None() && (strings.HasPrefix(addr, "https://") || strings.HasPrefix(addr, "http://")) {
		return strings.TrimSuffix(addr, "/")
	}
	return a.Scheme() + addr
}

func (c Config) StoreURL() string {
	if strings.HasPrefix(c.Storage.Endpoint, "https://") {
		return "https://" + c.StoreAddress
	}
	return c.StoreAuth().Scheme() + c.StoreAddress
}

const DefaultNamespace = "default"
const DefaultRetention int64 = 3 * 24 * 60 * 60

type Config struct {
	SDKReaders []string `json:"sdkReaders,omitempty"`

	LoadUpstream      *bool `json:"loadUpstream,omitempty"`
	PublishSessions   *bool `json:"publishSessions,omitempty"`
	SessionTTLSeconds int64 `json:"sessionTTLSeconds,omitempty"`

	MaxArchiveEvidence  int   `json:"maxArchiveEvidence,omitempty"`
	MaxArchivedSessions int   `json:"maxArchivedSessions,omitempty"`
	CacheMaxBytes       int64 `json:"cacheMaxBytes,omitempty"`
	CacheMaxFiles       int   `json:"cacheMaxFiles,omitempty"`
	CacheIdleSeconds    int64 `json:"cacheIdleSeconds,omitempty"`
	CallTTLSeconds      int64 `json:"callTTLSeconds,omitempty"`

	ReportPlugins                 []Plugin          `json:"reportPlugins,omitempty"`
	SubscriptionMode              string            `json:"subscriptionMode,omitempty"`
	TopologyFilters               []Plugin          `json:"topologyFilters,omitempty"`
	TopologyPostprocessors        []Plugin          `json:"topologyPostprocessors,omitempty"`
	Metadata                      Metadata          `json:"metadata,omitempty"`
	Auth                          Auth              `json:"auth"`
	AutoPublish                   map[string]Source `json:"autoPublish,omitempty"`
	OTLPListen                    string            `json:"otlpListen,omitempty"`
	MySQL                         *MySQL
	Redis                         *Redis
	Servers                       []string
	MaxSessionUploadBytes         *int `json:"maxSessionUploadBytes,omitempty"`
	CacheDir                      string
	StoreAddress                  string `json:"-"`
	Archives                      map[string]string
	Catalog                       string
	Storage                       Storage
	SyncSeconds                   int
	Namespace                     string `json:"namespace,omitempty"`
	Node                          string `json:"publisher,omitempty"`
	Listen, Server, Cert, Key, CA string
	Sessions                      map[string]Spec
	Nodes                         map[string]string
}
type Meta struct {
	// StoreBase is an HTTP write precondition, never persisted or sent to consumers.
	StoreBase *StoreBase `json:"-"`

	S3Blob         bool     `json:"s3_blob,omitempty"`
	Revision       int64    `json:"revision,omitempty"`
	StartedAt      int64    `json:"started_at,omitempty"`
	ExpiresAt      int64    `json:"expires_at,omitempty"`
	Metadata       Metadata `json:"metadata,omitempty"`
	Description    string   `json:"description,omitempty"`
	Format         string   `json:"format,omitempty"`
	Size           int      `json:"size,omitempty"`
	Retrieval      string   `json:"retrieval,omitempty"`
	Harness        string   `json:"harness"`
	HarnessVersion string   `json:"harnessVersion,omitempty"`
	Provider       string   `json:"provider"`
	Version        string   `json:"version"`
	Count          int      `json:"count"`
	Readers        []string `json:"readers,omitempty"`
	Readable       bool     `json:"readable"`
	Address        string   `json:"address,omitempty"`
}
type Registration struct {
	Stamp        int64           `json:"stamp,omitempty"`
	Recovered    bool            `json:"recovered,omitempty"`
	Observations []Observation   `json:"observations,omitempty"`
	Sessions     map[string]Meta `json:"sessions"`
}
type Graph struct {
	Recall                []RecallStep          `json:"recall,omitempty"`
	UpstreamStatus        string                `json:"upstream_status,omitempty"`
	Degraded              bool                  `json:"degraded,omitempty"`
	CallTTLSeconds        int64                 `json:"call_ttl_seconds,omitempty"`
	SessionTTLSeconds     int64                 `json:"session_ttl_seconds,omitempty"`
	PendingParents        []string              `json:"pending_parents,omitempty"`
	Calls                 map[string]Invocation `json:"calls,omitempty"`
	MaxSessionUploadBytes int                   `json:"max_session_upload_bytes"`
	SyncedAt              string                `json:"synced_at,omitempty"`
	Stale                 bool                  `json:"stale"`
	Version               string                `json:"version"`
	Sessions              map[string]Meta       `json:"sessions,omitempty"`
	Edges                 [][3]string           `json:"edges,omitempty"`
	Unchanged             bool                  `json:"unchanged,omitempty"`
}
type Query struct {
	// Local transport context is carried in the W3C header, never in JSON.
	UpstreamDisabled bool     `json:"-"`
	Calls            []string `json:"calls,omitempty"`
	SnapshotOnly     bool     `json:"snapshot_only,omitempty"`
	Invocation       string   `json:"invocation,omitempty"`
	Op               string   `json:"op,omitempty"`
	Session          string   `json:"session,omitempty"`
	Version          string   `json:"version,omitempty"`
	Since            string   `json:"since,omitempty"`
	Current          string   `json:"current,omitempty"`
}
type Record struct {
	Role   string `json:"role"`
	Text   string `json:"text"`
	Index  int    `json:"index"`
	Offset int    `json:"offset"`
}

var Name = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,47}$")

func ValidID(id string) bool {
	n, a, _ := strings.Cut(id, "/")
	return Name.MatchString(n) && Name.MatchString(a)
}
func Digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func Reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	var input io.Reader = http.MaxBytesReader(w, r.Body, 1<<20)
	if _, registration := v.(*Registration); registration && r.Header.Get("Content-Type") == PageMedia {
		data, _, err := readPages(http.MaxBytesReader(w, r.Body, MaxRegistration+8192), nil, MaxRegistration)
		if err != nil {
			http.Error(w, "invalid registration pages", 400)
			return false
		}
		input = bytes.NewReader(data)
	}
	d := json.NewDecoder(input)
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request", 400)
		return false
	}
	return true
}

type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

// PageTransfer belongs to one topology attempt. Commit Next only after the
// complete graph has also passed local validation and postprocessing.
type PageTransfer struct{ Previous, Next Pages }

func Call(client *http.Client, url string, in, out any) error {
	pages, paged := in.(*PageTransfer)
	if paged {
		in = pages.Previous.Inventory()
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	content := "application/json"
	if _, registration := in.(Registration); registration && len(b) > 1<<20 {
		if len(b) > MaxRegistration {
			return fmt.Errorf("registration exceeds %d bytes", MaxRegistration)
		}
		var encoded bytes.Buffer
		if err := writePages(&encoded, b, nil); err != nil {
			return err
		}
		b, content = encoded.Bytes(), PageMedia
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", content)
	if q, ok := in.(Query); ok && q.UpstreamDisabled {
		req.Header.Set("Baggage", LoadUpstreamKey+"=false")
	}
	if paged {
		req.Header.Set("Accept", PageMedia)
	}
	r, err := client.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(r.Body, 256))
		return &HTTPError{Status: r.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	if paged && r.Header.Get("Content-Type") == PageMedia {
		raw, next, err := readPages(r.Body, pages.Previous, MaxTopology)
		if err != nil {
			return err
		}
		if err = json.Unmarshal(raw, out); err != nil {
			return err
		}
		pages.Next = next
		return nil
	}
	limit := 8 << 20
	if q, ok := in.(Query); paged || ok && (q.Op == "topology" || q.Op == "upstream") {
		limit = MaxTopology
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		return err
	}
	if len(raw) > limit {
		return fmt.Errorf("response exceeds %d bytes", limit)
	}
	return json.Unmarshal(raw, out)
}
func HTTP(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 40 * time.Second, MaxHeaderBytes: 16384}
}
