package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc64"
	"io"
	"net/http"
)

// A single response pins one authorized snapshot. Each frame has a big-endian
// length and SHA-256, followed by the bytes. A zero length references a page
// already held by this client. The first frame describes the entire document.
const (
	PageMedia       = "application/vnd.bard.pages.v1"
	MaxTopology     = 128 << 20
	MaxRegistration = 6 << 20
	minPage         = 64 << 10
	maxPage         = 512 << 10
)

type Pages map[string][]byte
type Inventory []string

func (p Pages) Inventory() Inventory {
	ids := make(Inventory, 0, len(p))
	for id := range p {
		ids = append(ids, id)
	}
	return ids
}

// Content-defined boundaries resynchronize after an insertion or deletion.
// The rolling hash only chooses cuts. SHA-256 identifies the actual bytes.
var gear = crc64.MakeTable(crc64.ECMA)

func cutPage(b []byte) int {
	n := min(maxPage, len(b))
	var h uint64
	for i := minPage - 64; i < n; i++ {
		h = (h << 1) + gear[b[i]]
		if i+1 >= minPage && h&((1<<17)-1) == 0 {
			return i + 1
		}
	}
	return n
}

func writeFrame(w io.Writer, data []byte, have map[string]bool, header bool) error {
	var buf [4 + sha256.Size]byte
	sum := sha256.Sum256(data)
	copy(buf[4:], sum[:])
	if len(have) > 0 && have[hex.EncodeToString(sum[:])] {
		data = nil
	}
	binary.BigEndian.PutUint32(buf[:4], uint32(len(data)))
	if _, err := w.Write(buf[:]); err != nil {
		return err
	}
	if !header && len(data) > 0 {
		_, err := w.Write(data)
		return err
	}
	return nil
}

func writePages(w io.Writer, data []byte, inventory Inventory) error {
	have := make(map[string]bool, len(inventory))
	for _, id := range inventory {
		have[id] = true
	}
	if err := writeFrame(w, data, nil, true); err != nil {
		return err
	}
	for len(data) > 0 {
		n := cutPage(data)
		if err := writeFrame(w, data[:n], have, false); err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

func readPages(r io.Reader, prev Pages, limit int) ([]byte, Pages, error) {
	var header, frame [4 + sha256.Size]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, nil, err
	}
	total := int(binary.BigEndian.Uint32(header[:]))
	if total <= 0 || total > limit {
		return nil, nil, fmt.Errorf("invalid snapshot size %d (limit %d)", total, limit)
	}
	out := make([]byte, 0, min(total, 16<<20))
	next := Pages{}
	for len(out) < total {
		if _, err := io.ReadFull(r, frame[:]); err != nil {
			return nil, nil, err
		}
		n := int(binary.BigEndian.Uint32(frame[:]))
		key := hex.EncodeToString(frame[4:])
		data := prev[key]
		if n != 0 {
			if n < 0 || n > maxPage || n > total-len(out) {
				return nil, nil, errors.New("invalid page length")
			}
			data = make([]byte, n)
			if _, err := io.ReadFull(r, data); err != nil {
				return nil, nil, err
			}
		}
		if len(data) == 0 || len(data) > total-len(out) || len(data) < minPage && len(data) != total-len(out) || Digest(data) != key {
			return nil, nil, errors.New("missing or corrupt page")
		}
		next[key] = data
		out = append(out, data...)
	}
	sum := sha256.Sum256(out)
	var extra [1]byte
	if _, err := io.ReadFull(r, extra[:]); err != io.EOF || !bytes.Equal(sum[:], header[4:]) {
		return nil, nil, errors.New("invalid snapshot checksum or trailing data")
	}
	return out, next, nil
}

// Only negotiated, large responses use frames. Legacy clients retain JSON.
func (ids Inventory) Reply(w http.ResponseWriter, body []byte) {
	if ids != nil && len(body) >= minPage {
		if len(body) > MaxTopology {
			http.Error(w, "topology exceeds snapshot limit", 413)
			return
		}
		w.Header().Set("Content-Type", PageMedia)
		_ = writePages(w, body, ids)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
