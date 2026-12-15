package api

import (
	"bytes"
	"testing"
)

func TestSnapshotPages(t *testing.T) {
	base := bytes.Repeat([]byte("abcde"), 900000)
	var full, delta bytes.Buffer
	if err := writePages(&full, base, nil); err != nil {
		t.Fatal(err)
	}
	got, have, err := readPages(bytes.NewReader(full.Bytes()), nil, MaxTopology)
	if err != nil || !bytes.Equal(base, got) {
		t.Fatal(err)
	}
	updated := bytes.Clone(base)
	updated[len(updated)/2] = 'z'
	if err = writePages(&delta, updated, have.Inventory()); err != nil {
		t.Fatal(err)
	}
	got, _, err = readPages(bytes.NewReader(delta.Bytes()), have, MaxTopology)
	if err != nil || !bytes.Equal(got, updated) || delta.Len() >= full.Len()/2 {
		t.Fatal(err, full.Len(), delta.Len())
	}
	corrupt := bytes.Clone(full.Bytes())
	corrupt[len(corrupt)/2] ^= 1
	for _, bad := range [][]byte{nil, full.Bytes()[:full.Len()-1], corrupt, append(bytes.Clone(full.Bytes()), 1), delta.Bytes()} {
		if _, _, err := readPages(bytes.NewReader(bad), nil, MaxTopology); err == nil {
			t.Fatal("accepted incomplete snapshot")
		}
	}
	if _, _, err = readPages(bytes.NewReader(full.Bytes()), nil, len(base)-1); err == nil {
		t.Fatal("ignored receiver limit")
	}
}
