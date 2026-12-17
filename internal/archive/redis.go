package archive

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/klauspost/compress/s2"
	"github.com/redis/go-redis/v9"
)

// One logical Redis writer coordinates a bucket and trust partition. Neither
// the lock nor the S3 address includes a replica, revision or trace ID.
type redisIndex struct {
	client *redis.Client
	prefix string
}

func redisOptions(c api.Redis) (*redis.Options, error) {
	host, port, err := net.SplitHostPort(c.Address)
	n, e := strconv.Atoi(port)
	if err != nil || e != nil || host == "" || n < 1 || n > 65535 || c.MaxPending < 0 {
		return nil, errors.New("store.redis requires host:port and nonnegative maxPending")
	}
	opts := &redis.Options{Addr: c.Address, Username: c.User, MaxRetries: -1, DialTimeout: time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, ContextTimeoutEnabled: true, Protocol: 2}
	if c.PasswordEnv != "" {
		opts.Password = os.Getenv(c.PasswordEnv)
		if opts.Password == "" {
			return nil, errors.New("missing store.redis password environment variable")
		}
	}
	if c.TLS == nil || *c.TLS {
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host}
		if c.CA != "" {
			pem, err := os.ReadFile(c.CA)
			if err != nil {
				return nil, err
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, errors.New("invalid store.redis CA")
			}
			opts.TLSConfig.RootCAs = pool
		}
	} else if c.CA != "" {
		return nil, errors.New("store.redis.ca requires TLS")
	}
	return opts, nil
}

func openRedisStore(c api.Config) (Store, error) {
	if c.MySQL != nil || c.Storage.Type != "s3" {
		return nil, errors.New("store.redis requires S3 storage without store.mysql")
	}
	opts, err := redisOptions(*c.Redis)
	if err != nil {
		return nil, err
	}
	backend, err := Open(c.Storage)
	if err != nil {
		return nil, err
	}
	q, err := openQueue(c)
	if err != nil {
		return nil, err
	}
	client := redis.NewClient(opts)
	probe, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = client.Ping(probe).Err()
	if err == nil {
		_, err = q.Exec("PRAGMA user_version=1")
	} else if redisError(context.Background(), err) == errIndexOffline {
		var valid int
		if q.QueryRow("PRAGMA user_version").Scan(&valid) == nil && valid == 1 {
			err = nil
		}
	}
	if err != nil {
		q.Close()
		client.Close()
		return nil, fmt.Errorf("store.redis: %w", err)
	}
	scope := c.Storage.Bucket + "\x00" + (Service{Auth: c.Auth}).objectKey(c.Namespace, "")
	idx := &redisIndex{client: client, prefix: "bard:store:v1:" + api.Digest([]byte(scope)) + ":"}
	ctx, stop := context.WithCancel(context.Background())
	s := &indexedStore{locked: idx, queue: q, objects: backend.(objectStore), cancel: stop, done: make(chan struct{}), replayed: make(chan struct{})}
	go s.collect(ctx)
	go s.replay(ctx, Service{Store: s, Namespace: c.Namespace, Auth: c.Auth})
	return s, nil
}

func redisError(ctx context.Context, err error) error {
	if err == nil || ctx.Err() != nil {
		return err
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) || strings.HasPrefix(err.Error(), "READONLY ") || strings.HasPrefix(err.Error(), "LOADING ") || strings.HasPrefix(err.Error(), "MASTERDOWN ") {
		return errIndexOffline
	}
	return err
}

func (r *redisIndex) receipt(ctx context.Context, ticket string) ([]byte, error) {
	data, err := r.client.Get(ctx, r.prefix+"receipt:"+ticket).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, sql.ErrNoRows
	}
	return data, err
}

type redisHead struct {
	token             string
	current, previous api.Publication
	synced            bool
}

func (r *redisIndex) head(ctx context.Context, id string) (redisHead, error) {
	var h redisHead
	query, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	values, err := r.client.HMGet(query, r.prefix+id, "token", "policy", "previous", "synced").Result()
	if err != nil {
		return h, redisError(ctx, err)
	}
	h.token, _ = values[0].(string)
	if values[0] == nil {
		return h, nil
	}
	policy, _ := values[1].(string)
	if h.token == "" || json.Unmarshal([]byte(policy), &h.current) != nil || !h.current.Meta.Valid() {
		return h, failure(502, "invalid Redis Session policy")
	}
	if values[2] != nil {
		old, _ := values[2].(string)
		if json.Unmarshal([]byte(old), &h.previous) != nil || !h.previous.Meta.Valid() {
			return h, failure(502, "invalid previous Redis policy")
		}
	}
	h.synced = values[3] == "1"
	return h, nil
}

// Only a matching generation may publish. Move compressed bytes in Redis
// without copying them through Lua. SET and EXPIREAT run atomically in this
// script and retain the original deadlines on Redis 5.
var commitRedis = redis.NewScript(`
local k = KEYS[1]
local now = tonumber(redis.call('TIME')[1])
if tonumber(ARGV[4]) <= now then return -1 end
if (redis.call('HGET', k, 'token') or '') ~= ARGV[1] then return 0 end
local prev = redis.call('HGET', k, 'policy')
if prev and redis.call('HGET', k, 'version') ~= ARGV[3] then
 if redis.call('EXISTS', KEYS[2]) == 0 then return -2 end
 redis.call('RENAME', KEYS[2], KEYS[3])
 redis.call('HSET', k, 'previous', prev)
elseif not prev then
 redis.call('DEL', KEYS[3])
end
redis.call('SET', KEYS[2], ARGV[6])
redis.call('EXPIREAT', KEYS[2], ARGV[4])
redis.call('HSET', k, 'token', ARGV[2], 'version', ARGV[3], 'policy', ARGV[5], 'synced', '0')
redis.call('EXPIREAT', k, ARGV[4])
if redis.call('TTL', KEYS[3]) > tonumber(ARGV[4])-now then redis.call('EXPIREAT', KEYS[3], ARGV[4]) end
redis.call('ZADD', KEYS[4], now, ARGV[7])
if ARGV[8] ~= '' then
 redis.call('SET', KEYS[5], ARGV[8])
 redis.call('EXPIREAT', KEYS[5], tonumber(ARGV[4])+86400)
end
return 1
`)

func nonce() string {
	var b [24]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (s *indexedStore) putLocked(ctx context.Context, key string, doc stored) error {
	start := time.Now()
	idx := s.locked
	id := api.Digest([]byte(key))
	k := idx.prefix + id
	h, err := idx.head(ctx, id)
	if err != nil {
		return err
	}
	if doc.Meta.StoreConflict(h.current.Meta) {
		return ErrConflict
	}
	policy, err := json.Marshal(doc.Publication)
	if err != nil {
		return err
	}
	ticket, _ := ctx.Value(replayKey{}).(string)
	var receipt []byte
	if ticket != "" {
		receipt, _ = json.Marshal(doc.Meta.StoreReceipt())
	}
	code, err := commitRedis.Run(ctx, idx.client, []string{k, k + ":body", k + ":previous", idx.prefix + "due", idx.prefix + "receipt:" + ticket}, h.token, nonce(), doc.Meta.Version, doc.Meta.ExpiresAt, policy, s2.Encode(nil, doc.Data), id, receipt).Int()
	if err != nil {
		return redisError(ctx, err)
	}
	switch code {
	case 0:
		return ErrConflict
	case -1:
		return failure(410, "expired Session")
	case 1:
		s.cache.remember(key, doc, doc.Meta, start)
		return nil
	default:
		return failure(502, "missing Redis repair body")
	}
}

var readRedisBody = redis.NewScript(`
if redis.call('HGET',KEYS[1],'token') ~= ARGV[1] then return false end
return redis.call('GET',KEYS[2])
`)

func (r *redisIndex) body(ctx context.Context, id string, h redisHead, previous bool) ([]byte, error) {
	k := r.prefix + id
	field, meta := ":body", h.current.Meta
	if previous {
		field, meta = ":previous", h.previous.Meta
	}
	result, err := readRedisBody.Run(ctx, r.client, []string{k, k + field}, h.token).Text()
	if errors.Is(err, redis.Nil) {
		return nil, ErrConflict
	}
	if err != nil {
		return nil, redisError(ctx, err)
	}
	raw, err := decodePending([]byte(result), meta.Size)
	if err != nil || api.Digest(raw) != meta.Version {
		return nil, failure(502, "invalid Redis repair body")
	}
	return raw, nil
}

var repairRedis = redis.NewScript(`
if redis.call('HGET',KEYS[1],'token') == ARGV[1] then
 redis.call('HSET',KEYS[1],'synced','0')
 redis.call('ZADD',KEYS[2],0,ARGV[2])
end
return 1
`)

func (s *indexedStore) getLocked(ctx context.Context, key, version string) (stored, api.Meta, error) {
	start := time.Now()
	idx := s.locked
	id := api.Digest([]byte(key))
	h, err := idx.head(ctx, id)
	head := h.current.Meta
	if err != nil {
		return stored{}, head, err
	}
	if h.token == "" || head.Expired(start.Unix()) {
		return stored{}, head, ErrMissing
	}
	doc := stored{Publication: h.current}
	previous := version != "" && version != head.Version
	if previous {
		if h.previous.Meta.Version != version || h.previous.Meta.Expired(start.Unix()) {
			return stored{}, head, ErrConflict
		}
		doc.Publication = h.previous
	}
	if cached, ok := s.cache.lookup(key, doc.Meta.Version, false); ok {
		doc.Data = cached.Data
	} else {
		if h.synced && !previous {
			read, cancel := context.WithTimeout(ctx, 3*time.Second)
			data, e := s.objects.Get(read, fixedPath(id))
			cancel()
			if e == nil && api.Digest(data) == head.Version {
				doc.Data = data
			} else if e == nil || errors.Is(e, ErrMissing) {
				// A delayed PUT can outlive the Redis lease on a non-CAS bucket.
				_ = repairRedis.Run(ctx, idx.client, []string{idx.prefix + id, idx.prefix + "due"}, h.token, id).Err()
			}
		}
		if doc.Data == nil {
			doc.Data, err = idx.body(ctx, id, h, previous)
		}
	}
	if err == nil {
		s.cache.remember(key, doc, head, start)
	}
	return doc, head, err
}
