package archive

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/minio/minio-go/v7"
	"github.com/redis/go-redis/v9"
)

const uploadLease = 15 * time.Second

func fixedPath(id string) string { return "bard/index/redis/v1/" + id }

// The lease belongs to this attempt, not to a host. An expired writer
// may neither renew the replacement's lease nor mark its own upload current.
var acquireRedisLock = redis.NewScript(`
if redis.call('EXISTS',KEYS[1]) ~= 0 then return 0 end
redis.call('SET',KEYS[1],ARGV[1])
return redis.call('PEXPIRE',KEYS[1],ARGV[2])
`)
var renewRedisLock = redis.NewScript(`
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('PEXPIRE',KEYS[1],ARGV[2])
`)
var releaseRedisLock = redis.NewScript(`
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('DEL',KEYS[1])
`)
var finishRedisWork = redis.NewScript(`
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return 0 end
if (redis.call('HGET',KEYS[2],'token') or '') ~= ARGV[2] then return 0 end
local now=tonumber(redis.call('TIME')[1])
if ARGV[4]=='retry' then
 redis.call('ZADD',KEYS[3],now+3,ARGV[3])
elseif ARGV[2]=='' then
 redis.call('ZREM',KEYS[3],ARGV[3])
else
 redis.call('HSET',KEYS[2],'synced','1')
 redis.call('ZADD',KEYS[3],math.min(now+900,tonumber(ARGV[4])),ARGV[3])
end
return 1
`)

func (r *redisIndex) renew(ctx context.Context, lock, owner string, cancel context.CancelFunc, done chan struct{}) {
	defer close(done)
	tick := time.NewTicker(uploadLease / 3)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			ok, err := renewRedisLock.Run(ctx, r.client, []string{lock}, owner, uploadLease.Milliseconds()).Int()
			if err != nil || ok != 1 {
				cancel()
				return
			}
		}
	}
}

func (s *indexedStore) syncLocked(ctx context.Context) error {
	r := s.locked
	now, err := r.client.Time(ctx).Result()
	if err != nil {
		return err
	}
	ids, err := r.client.ZRangeByScore(ctx, r.prefix+"due", &redis.ZRangeBy{Min: "-inf", Max: strconv.FormatInt(now.Unix(), 10), Count: 64}).Result()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !api.Version.MatchString(id) {
			return errors.New("invalid Redis transfer ID")
		}
		if err := s.transferLocked(ctx, id); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("Store fixed-key transfer deferred: %v", err)
		}
	}
	return nil
}

func (s *indexedStore) transferLocked(ctx context.Context, id string) error {
	r := s.locked
	key := r.prefix + id
	lock, owner := key+":lock", nonce()
	got, err := acquireRedisLock.Run(ctx, r.client, []string{lock}, owner, uploadLease.Milliseconds()).Int()
	if err != nil || got != 1 {
		return err
	}
	ioctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	done := make(chan struct{})
	go r.renew(ioctx, lock, owner, cancel, done)
	defer func() {
		cancel()
		<-done
		cleanup, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		_ = releaseRedisLock.Run(cleanup, r.client, []string{lock}, owner).Err()
	}()
	// A different replica may have completed the work since the queue scan.
	due, err := r.client.ZScore(ioctx, r.prefix+"due", id).Result()
	if errors.Is(err, redis.Nil) {
		return nil
	}
	if err != nil {
		return err
	}
	now, err := r.client.Time(ioctx).Result()
	if err != nil || due > float64(now.Unix()) {
		return err
	}
	h, err := r.head(ioctx, id)
	if err != nil {
		return err
	}
	err = s.writeFixed(ioctx, id, h)
	when := strconv.FormatInt(h.current.Meta.ExpiresAt, 10)
	if err != nil {
		when = "retry"
	}
	_, ack := finishRedisWork.Run(ctx, r.client, []string{lock, key, r.prefix + "due"}, owner, h.token, id, when).Int()
	return errors.Join(err, ack)
}

func (s *indexedStore) writeFixed(ctx context.Context, id string, h redisHead) error {
	b, path := s.objects.bucket, fixedPath(id)
	if h.token == "" {
		return s.objects.client.RemoveObject(ctx, b, path, minio.RemoveObjectOptions{})
	}
	if h.synced {
		// A lost lease can leave an old PUT in flight. Check even cold keys.
		info, err := s.objects.client.StatObject(ctx, b, path, minio.StatObjectOptions{})
		if err == nil && info.Metadata.Get("X-Amz-Meta-Bard-Version") == h.current.Meta.Version && info.Size == int64(h.current.Meta.Size) {
			return nil
		}
		if err != nil && minio.ToErrorResponse(err).StatusCode != 404 {
			return err
		}
	}
	body, err := s.locked.body(ctx, id, h, false)
	if err != nil {
		return err
	}
	_, err = s.objects.client.PutObject(ctx, b, path, bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{
		DisableMultipart: true, ContentType: "application/octet-stream", UserMetadata: map[string]string{"Bard-Version": h.current.Meta.Version},
	})
	return err
}
