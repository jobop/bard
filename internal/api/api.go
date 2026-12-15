package api

import (
	"crypto/sha256"
	"encoding/json"

	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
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
	Type, Endpoint, Bucket, Region string
	Insecure                       bool
}
type MySQL struct {
	Cluster, Address, Socket, Database, User, PasswordEnv, CA string
	Generation                                                uint64
}
type Source struct {
	Mode        string   `json:"mode,omitempty"`
	Metadata    Metadata `json:"metadata,omitempty"`
	Description string   `json:"description,omitempty"`
	Path        string
	Readers     []string
	Native      bool
	AutoArchive bool
}
type Auth struct {
	Mode string `json:"mode"`
}

func (a Auth) None() bool { return a.Mode == "none" }
func (a Auth) Scheme() string {
	if a.None() {
		return "http://"
	}
	return "https://"
}

type Config struct {
	ReportPlugins                                         []Plugin          `json:"reportPlugins,omitempty"`
	TopologyFilters                                       []Plugin          `json:"topologyFilters,omitempty"`
	TopologyPostprocessors                                []Plugin          `json:"topologyPostprocessors,omitempty"`
	Metadata                                              Metadata          `json:"metadata,omitempty"`
	Auth                                                  Auth              `json:"auth"`
	AutoPublish                                           map[string]Source `json:"autoPublish,omitempty"`
	OTLPListen                                            string            `json:"otlpListen,omitempty"`
	MySQL                                                 *MySQL
	Servers                                               []string
	MaxSessionUploadBytes                                 *int `json:"maxSessionUploadBytes,omitempty"`
	CacheDir                                              string
	Archive                                               string
	Archives                                              map[string]string
	Catalog                                               string
	Storage                                               Storage
	SyncSeconds                                           int
	Node, Topic, Listen, Advertise, Server, Cert, Key, CA string
	Sessions                                              map[string]Spec
	Nodes                                                 map[string]string
}
type Meta struct {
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
	Observations []Observation   `json:"observations,omitempty"`
	Address      string          `json:"address"`
	Sessions     map[string]Meta `json:"sessions"`
}
type Graph struct {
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
	Calls        []string `json:"calls,omitempty"`
	SnapshotOnly bool     `json:"snapshot_only,omitempty"`
	Invocation   string   `json:"invocation,omitempty"`
	Op           string   `json:"op,omitempty"`
	Session      string   `json:"session,omitempty"`
	Version      string   `json:"version,omitempty"`
	Since        string   `json:"since,omitempty"`
	Current      string   `json:"current,omitempty"`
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
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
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
func Call(client *http.Client, url string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	r, err := client.Post(url, "application/json", strings.NewReader(string(b)))
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		msg, _ := io.ReadAll(io.LimitReader(r.Body, 256))
		return &HTTPError{Status: r.StatusCode, Message: strings.TrimSpace(string(msg))}
	}
	return json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(out)
}
func HTTP(h http.Handler) *http.Server {
	return &http.Server{Handler: h, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 40 * time.Second, MaxHeaderBytes: 16384}
}
