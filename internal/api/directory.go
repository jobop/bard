package api

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

const DirectoryMedia = "application/vnd.bard.directory.v2"
const BucketCount = 1024

// Bound a single record, independently of the number of records in a namespace.
const MaxDirectoryLine = 16 << 20

type Manifest [BucketCount]string

func Bucket(kind, id string) int {
	h := sha256.Sum256([]byte(kind + "/" + id))
	return int(binary.BigEndian.Uint16(h[:2])) % BucketCount
}

type RecordKey struct{ Kind, ID string }
type DirectorySink interface {
	BeginBucket(int) error
	Put(RecordKey, []byte) error
	EndBucket() error
}

// The final digest commits to the header and every bucket, including the
// unchanged ones. An interrupted stream cannot look like a shorter directory.
func root(header []byte, hashes *Manifest) string {
	h := sha256.New()
	h.Write(header)
	for _, v := range hashes {
		io.WriteString(h, v)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Only the sender's authorized projection is split. Buffer one bucket at a
// time so a large namespace never needs a second full JSON representation.
func WriteDirectory(dst io.Writer, g Graph, prev *Manifest) error {
	var groups [BucketCount][]RecordKey
	add := func(kind, id string) { i := Bucket(kind, id); groups[i] = append(groups[i], RecordKey{kind, id}) }
	for id := range g.Sessions {
		add("s", id)
	}
	for id := range g.Calls {
		add("c", id)
	}
	for _, id := range g.PendingParents {
		add("p", id)
	}
	meta := g
	meta.Sessions, meta.Calls, meta.PendingParents = nil, nil, nil
	header, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(dst, 64<<10)
	if _, err = fmt.Fprintf(w, "%s\n", header); err != nil {
		return err
	}
	var next Manifest
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for i, items := range groups {
		slices.SortFunc(items, func(a, b RecordKey) int {
			if a.Kind != b.Kind {
				return strings.Compare(a.Kind, b.Kind)
			}
			return strings.Compare(a.ID, b.ID)
		})
		buf.Reset()
		for _, key := range items {
			start := buf.Len()
			fmt.Fprintf(&buf, "%s %s ", key.Kind, key.ID)
			switch key.Kind {
			case "s":
				err = enc.Encode(g.Sessions[key.ID])
			case "c":
				err = enc.Encode(g.Calls[key.ID])
			case "p":
				buf.WriteString("null\n")
			}
			if err != nil {
				return err
			}
			if buf.Len()-start >= MaxDirectoryLine {
				return errors.New("directory record too large")
			}
		}
		next[i] = Digest(buf.Bytes())
		if prev == nil && len(items) == 0 || prev != nil && prev[i] == next[i] {
			continue
		}
		if _, err = fmt.Fprintf(w, "%d %d %s\n", i, len(items), next[i]); err != nil {
			return err
		}
		if _, err = w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	if _, err = fmt.Fprintf(w, "end %s\n", root(header, &next)); err != nil {
		return err
	}
	return w.Flush()
}

var errStream = errors.New("invalid or incomplete directory stream")

// All sink writes are tentative until the caller commits the resulting view.
func ReadDirectory(src io.Reader, prev *Manifest, sink DirectorySink) (Graph, *Manifest, error) {
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 64<<10), MaxDirectoryLine)
	var g Graph
	if !scan.Scan() {
		return g, nil, errStream
	}
	header := bytes.Clone(scan.Bytes())
	if json.Unmarshal(header, &g) != nil || g.Version == "" || g.Unchanged || g.Sessions != nil || g.Calls != nil || g.PendingParents != nil || g.Edges != nil || g.SessionTTLSeconds <= 0 || g.SessionTTLSeconds > 31536000 {
		return g, nil, errStream
	}
	next := new(Manifest)
	if prev != nil {
		*next = *prev
	} else {
		empty := Digest(nil)
		for i := range next {
			next[i] = empty
		}
	}
	last := -1
	for scan.Scan() {
		line := scan.Text()
		if strings.HasPrefix(line, "end ") {
			if line != "end "+root(header, next) || scan.Scan() || scan.Err() != nil {
				return g, nil, errStream
			}
			for _, hash := range next {
				if !Version.MatchString(hash) {
					return g, nil, errStream
				}
			}
			return g, next, nil
		}
		fields := strings.SplitN(line, " ", 3)
		if len(fields) != 3 {
			return g, nil, errStream
		}
		i, e := strconv.Atoi(fields[0])
		n, e2 := strconv.Atoi(fields[1])
		if e != nil || e2 != nil || n < 0 || i <= last || i >= BucketCount || !Version.MatchString(fields[2]) {
			return g, nil, errStream
		}
		last = i
		if err := sink.BeginBucket(i); err != nil {
			return g, nil, err
		}
		h := sha256.New()
		previous := ""
		for range n {
			if !scan.Scan() {
				return g, nil, errStream
			}
			raw := scan.Bytes()
			h.Write(raw)
			h.Write([]byte{'\n'})
			kind, rest, _ := bytes.Cut(raw, []byte(" "))
			id, value, ok := bytes.Cut(rest, []byte(" "))
			k := RecordKey{string(kind), string(id)}
			order := k.Kind + "/" + k.ID
			if !ok || order <= previous || Bucket(k.Kind, k.ID) != i {
				return g, nil, errStream
			}
			previous = order
			if err := sink.Put(k, value); err != nil {
				return g, nil, err
			}
		}
		next[i] = hex.EncodeToString(h.Sum(nil))
		if next[i] != fields[2] {
			return g, nil, errStream
		}
		if err := sink.EndBucket(); err != nil {
			return g, nil, err
		}
	}
	if err := scan.Err(); err != nil {
		return g, nil, err
	}
	return g, nil, errStream
}
