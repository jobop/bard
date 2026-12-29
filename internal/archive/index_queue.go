package archive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
)

type writeQueue struct {
	*sql.DB
	limit int
	scope string
}

type replayKey struct{}

type replayTicket struct {
	id          string
	appendEvent bool
}

// Persist the same wire receipt as the synchronous writer, even if the
// process stops after the index commit and before updating its local queue.
func replayReceipt(ctx context.Context, m api.Meta) (string, []byte) {
	t, ok := ctx.Value(replayKey{}).(replayTicket)
	if !ok {
		return "", nil
	}
	receipt := writeReceipt{StoreReceipt: m.StoreReceipt()}
	if t.appendEvent {
		receipt.Size = m.Size
	}
	raw, _ := json.Marshal(receipt)
	return t.id, raw
}

func openQueue(c api.Config) (*writeQueue, error) {
	var dir string
	var limit int
	var scope []byte
	if cfg := c.Redis; cfg != nil {
		dir, limit = cfg.StateDir, cfg.MaxPending
		scope, _ = json.Marshal([]any{"redis", cfg.Address, c.Storage.Endpoint, c.Storage.Bucket, c.Namespace, c.Auth.None()})
	} else {
		cfg := c.MySQL
		dir, limit = cfg.StateDir, cfg.MaxPending
		scope, _ = json.Marshal([]any{cfg.Address, cfg.Socket, cfg.Database, c.Storage.Endpoint, c.Storage.Bucket, c.Namespace, c.Auth.None()})
	}
	if dir == "" {
		dir = ".bard-store"
	}

	if limit == 0 {
		limit = 1000
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || !localfs.Private(dir, info) {
		return nil, errors.New("stateDir must be a private directory")
	}

	path, err := filepath.Abs(filepath.Join(dir, api.Digest(scope)+".sqlite"))
	if err != nil {
		return nil, err
	}
	f, err := localfs.OpenState(path)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	u := localfs.SQLiteURL(path)
	u.RawQuery = "_txlock=immediate&_pragma=synchronous(FULL)&_pragma=locking_mode(EXCLUSIVE)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL;
 CREATE TABLE IF NOT EXISTS writes(seq INTEGER PRIMARY KEY, ticket TEXT UNIQUE, k TEXT NOT NULL, info BLOB, body BLOB, code INTEGER NOT NULL, result BLOB, expires INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS fifo ON writes(code,seq);
 CREATE INDEX IF NOT EXISTS expiry ON writes(expires);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &writeQueue{db, limit, api.Digest(scope)}, nil
}

// An accepted write is local only. Keep the original precondition and
// deadline, including for event appends. Never rebase during recovery.
func (q *writeQueue) enqueue(ctx context.Context, key string, item storeWrite, data []byte) (string, error) {
	info, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	ticket := api.Digest(append([]byte(q.scope+key+"\n"), info...))
	tx, err := q.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM writes WHERE ticket=?)", ticket).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return ticket, nil
	}
	var n int
	var used int64
	if err = tx.QueryRowContext(ctx, "SELECT count(*),coalesce(sum(length(body)+length(info)),0) FROM writes WHERE code=202").Scan(&n, &used); err != nil {
		return "", err
	}
	if n >= q.limit || used+int64(len(data)+len(info)) > 1<<30 {
		return "", failure(507, "local Store queue full")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO writes(ticket,k,info,body,code,expires) VALUES(?,?,?,?,202,?)", ticket, key, info, data, item.Meta.ExpiresAt); err != nil {
		return "", err
	}
	return ticket, tx.Commit()
}

func (s *indexedStore) accept(w http.ResponseWriter, r *http.Request, key string, item storeWrite, data []byte) {
	ticket, err := s.queue.enqueue(r.Context(), key, item, data)
	if err != nil {
		writeFailure(w, err)
		return
	}
	w.Header().Set("Location", r.URL.Path+"?receipt="+ticket)
	// A successful local commit never implies shared visibility.
	s.lookupStatus(w, r, key, ticket)
}
func (s *indexedStore) status(w http.ResponseWriter, r *http.Request, key string) {
	s.lookupStatus(w, r, key, r.URL.Query().Get("receipt"))
}
func (s *indexedStore) lookupStatus(w http.ResponseWriter, r *http.Request, key, ticket string) {
	var result []byte
	var code int
	err := s.queue.QueryRowContext(r.Context(), "SELECT code,result FROM writes WHERE ticket=? AND k=?", ticket, key).Scan(&code, &result)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		writeFailure(w, err)
		return
	}
	// Only the polling endpoint wraps a committed receipt in a status object.
	if code == http.StatusOK && r.Method != http.MethodGet {
		var receipt writeReceipt
		if json.Unmarshal(result, &receipt) != nil || receipt.Version == "" || (r.Method == http.MethodPost && receipt.Size <= 0) {
			// Older queued appends lack the final size. Retry against the live index.
			http.Error(w, "incomplete Store receipt", http.StatusServiceUnavailable)
			return
		}
		api.Reply(w, receipt)
		return
	}
	sendStatus(w, ticket, code, result)
}
func sendStatus(w http.ResponseWriter, ticket string, code int, result []byte) {
	status := map[int]string{200: "committed", 202: "accepted", 409: "conflict", 410: "expired"}[code]
	if status == "" {
		status = "rejected"
	}
	out := map[string]any{"status": status, "receipt_id": ticket}
	if code == 202 {
		w.Header().Set("Retry-After", "1")
	}
	if code == 200 {
		out["receipt"] = json.RawMessage(result)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(out)
}

func (s *indexedStore) replay(ctx context.Context, svc Service) {
	defer close(s.replayed)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if _, err := s.queue.ExecContext(ctx, "DELETE FROM writes WHERE expires<=unixepoch() AND code<>202"); err != nil && ctx.Err() == nil {
			log.Printf("Store receipt cleanup failed: %v", err)
		}
		for range 64 {
			err := s.replayOne(ctx, svc)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
					log.Printf("Store replay deferred: %v", err)
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Second):
					}
				}
				break
			}
		}
	}
}

func (s *indexedStore) replayOne(ctx context.Context, svc Service) error {
	var ticket, key string
	var info, body, result []byte
	err := s.queue.QueryRowContext(ctx, "SELECT ticket,k,info,body FROM writes WHERE code=202 ORDER BY seq LIMIT 1").Scan(&ticket, &key, &info, &body)
	if err != nil {
		return err
	}
	var item storeWrite
	if json.Unmarshal(info, &item) != nil || key != svc.objectKey(svc.Namespace, item.ID) || api.Digest(body) != item.Meta.Version || api.Digest(append([]byte(s.queue.scope+key+"\n"), info...)) != ticket {
		return errors.New("corrupt Store queue entry")
	}
	code := 200
	// A crash between the shared commit and SQLite acknowledgement must
	// not turn a successful replay into a conflict with a later writer.
	if s.locked != nil {
		result, err = s.locked.receipt(ctx, ticket)
	} else {
		err = s.db.QueryRowContext(ctx, "SELECT receipt FROM bard_store_receipts WHERE ticket=?", ticket).Scan(&result)
	}
	if errors.Is(err, sql.ErrNoRows) {
		owner, _, _ := strings.Cut(item.ID, "/")
		receipt, e := svc.applyWrite(context.WithValue(ctx, replayKey{}, replayTicket{ticket, item.Limit > 0}), owner, item, body)
		if e != nil {
			var failure *api.HTTPError
			if !errors.As(e, &failure) || failure.Status >= 500 {
				return e
			}
			code = failure.Status
			if code == 404 {
				code = 409
			}
		} else {
			result, _ = json.Marshal(receipt)
		}
	} else if err != nil {
		return err
	}
	_, err = s.queue.ExecContext(ctx, "UPDATE writes SET code=?,result=?,body=NULL,info=NULL,expires=unixepoch()+86400 WHERE ticket=?", code, result, ticket)
	return err
}
