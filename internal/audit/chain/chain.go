// Package chain is what makes an audit trail evidence: how an entry is
// written down, how each entry's hash covers the one before it, and how a
// checkpoint is signed. The audit service writes trails with it, and the
// pulse CLI checks them with it, so a customer checks with our own rules.
package chain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// An Entry is one entry of an organization's trail, as it's written down.
type Entry struct {
	Seq       int64     `json:"seq"`
	ID        string    `json:"id"`
	Tenant    string    `json:"tenant"`
	Time      time.Time `json:"time"` // when it happened
	Service   string    `json:"service"`
	Action    string    `json:"action"`
	Actor     Party     `json:"actor"`
	Target    Party     `json:"target"`
	Changes   []Change  `json:"changes,omitempty"`
	RequestID string    `json:"request_id,omitempty"`
	Address   string    `json:"address,omitempty"`
	Client    string    `json:"client,omitempty"`
}

// A Party is an actor, or a target.
type Party struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// A Change is one field, before and after.
type Change struct {
	Field  string `json:"field"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Encode writes an entry down, once. These bytes are what we store, what we
// hash, and what we export, and nobody ever encodes the entry again.
func Encode(e Entry) ([]byte, error) {
	return json.Marshal(e)
}

// Genesis is what the first entry of every trail follows: 32 zero bytes.
var Genesis = make(Digest, sha256.Size)

// Hash is an entry's hash: SHA-256 over the hash of the entry before it,
// then the entry's own bytes.
func Hash(prev, body []byte) Digest {
	sum := sha256.New()
	sum.Write(prev)
	sum.Write(body)
	return sum.Sum(nil)
}

// A Digest is a hash, written as hex.
type Digest []byte

func (d Digest) MarshalJSON() ([]byte, error) {
	return json.Marshal(hex.EncodeToString(d))
}

func (d *Digest) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	raw, err := hex.DecodeString(s)
	*d = raw
	return err
}

func (d Digest) String() string { return hex.EncodeToString(d) }

// A Link is one entry in its place: a line of an export.
type Link struct {
	Seq   int64           `json:"seq"`
	Prev  Digest          `json:"prev"`
	Hash  Digest          `json:"hash"`
	Entry json.RawMessage `json:"entry"` // the stored bytes, as they are
}

// A Break is the first place a trail stops being true.
type Break struct {
	Seq int64
	Why string
}

func (b *Break) Error() string {
	return fmt.Sprintf("entry %d: %s", b.Seq, b.Why)
}

// A Walk checks a trail one link at a time, in order, and each checkpoint
// as it reaches the entry the checkpoint signed.
type Walk struct {
	next        int64  // the entry we expect
	prev        Digest // the hash it must follow
	checkpoints []Checkpoint
	Entries     int64 // links checked
	Signed      int64 // checkpoints that agreed
}

// NewWalk starts at the first entry of a trail, with checkpoints in order.
func NewWalk(checkpoints ...Checkpoint) *Walk {
	return From(0, Genesis, checkpoints...)
}

// From starts after entry seq, whose hash we already trust, like one a
// checkpoint signed.
func From(seq int64, hash Digest, checkpoints ...Checkpoint) *Walk {
	return &Walk{next: seq + 1, prev: hash, checkpoints: checkpoints}
}

// Resume starts wherever the first link it's given says: an export of a
// range of time trusts where its range begins, and checks everything after.
func Resume(checkpoints ...Checkpoint) *Walk {
	return &Walk{checkpoints: checkpoints}
}

// Next checks one link, and returns a Break at the first thing that isn't true.
func (w *Walk) Next(l Link) error {
	if w.next == 0 {
		w.next, w.prev = l.Seq, l.Prev
	}
	switch {
	case l.Seq > w.next:
		return &Break{w.next, "it's missing"}
	case l.Seq < w.next:
		return &Break{l.Seq, "it's there twice"}
	case !bytes.Equal(l.Prev, w.prev):
		return &Break{l.Seq, "it doesn't follow the entry before it"}
	case !bytes.Equal(Hash(l.Prev, l.Entry), l.Hash):
		return &Break{l.Seq, "it isn't what was written: its hash doesn't match"}
	}
	var e Entry
	if err := json.Unmarshal(l.Entry, &e); err != nil || e.Seq != l.Seq {
		return &Break{l.Seq, "it says it's another entry"}
	}
	for len(w.checkpoints) > 0 && w.checkpoints[0].Seq == l.Seq {
		cp := w.checkpoints[0]
		if !bytes.Equal(cp.Hash, l.Hash) {
			return &Break{l.Seq, "the checkpoint signed " + cp.At.Format(time.RFC3339) + " says otherwise"}
		}
		w.checkpoints, w.Signed = w.checkpoints[1:], w.Signed+1
	}
	w.prev, w.next, w.Entries = l.Hash, l.Seq+1, w.Entries+1
	return nil
}

// Done is the end of the links: a checkpoint for an entry we never reached
// means the trail lost its end.
func (w *Walk) Done() error {
	if len(w.checkpoints) > 0 && w.checkpoints[0].Seq >= w.next {
		return &Break{w.next, "it's missing: a checkpoint signed entry " + fmt.Sprint(w.checkpoints[0].Seq)}
	}
	return nil
}

// Head is the hash of the last link checked, and its number.
func (w *Walk) Head() (int64, Digest) {
	return w.next - 1, w.prev
}
