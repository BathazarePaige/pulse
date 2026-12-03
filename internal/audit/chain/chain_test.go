package chain

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"
)

// The hash is SHA-256 over the hash before and the entry's bytes, and nothing
// else: these two were worked out with another tool, not with this code.
func TestHashVectors(t *testing.T) {
	first := Hash(Genesis, []byte(`{"seq":1,"action":"monitor.deleted"}`))
	if first.String() != "ade82ce8478ae0a5b24fd93eb40e22b5bc142a89647309fcf6b5b5aa5ea39a34" {
		t.Fatalf("entry 1: got %s", first)
	}
	second := Hash(first, []byte(`{"seq":2,"action":"api_key.created"}`))
	if second.String() != "253abddc48d41ca7dd9355d203113f08e74b11352272ccad2cf5ef84481bad92" {
		t.Fatalf("entry 2: got %s", second)
	}
}

// links makes a trail of n entries, the way the audit service writes one.
func links(t *testing.T, n int) []Link {
	t.Helper()
	var out []Link
	prev := Genesis
	for seq := int64(1); seq <= int64(n); seq++ {
		body, err := Encode(Entry{Seq: seq, Action: "monitor.changed", Time: time.Unix(seq, 0).UTC()})
		if err != nil {
			t.Fatal(err)
		}
		hash := Hash(prev, body)
		out = append(out, Link{Seq: seq, Prev: prev, Hash: hash, Entry: body})
		prev = hash
	}
	return out
}

// walk checks every link, and returns the first break.
func walk(w *Walk, ls []Link) error {
	for _, l := range ls {
		if err := w.Next(l); err != nil {
			return err
		}
	}
	return w.Done()
}

// A changed entry, a missing one and one slipped in are each found at the
// first entry that stops being true.
func TestWalkFindsTheFirstBreak(t *testing.T) {
	changed := links(t, 5)
	changed[2].Entry = []byte(`{"seq":3,"action":"monitor.created"}`)
	missing := links(t, 5)
	missing = append(missing[:3], missing[4:]...)
	forged := links(t, 5)
	extra, _ := Encode(Entry{Seq: 3, Action: "member.removed"})
	forged = append(forged[:2], append([]Link{{Seq: 3, Prev: forged[1].Hash,
		Hash: Hash(forged[1].Hash, extra), Entry: extra}}, forged[2:]...)...)
	for i := 3; i < len(forged); i++ {
		forged[i].Seq++ // everything after it moves down one
	}
	for _, tt := range []struct {
		name  string
		links []Link
		seq   int64
	}{{"changed", changed, 3}, {"removed", missing, 4}, {"inserted", forged, 4}} {
		t.Run(tt.name, func(t *testing.T) {
			var broken *Break
			if err := walk(NewWalk(), tt.links); !errors.As(err, &broken) || broken.Seq != tt.seq {
				t.Fatalf("got %v, want a break at entry %d", err, tt.seq)
			}
		})
	}
	if err := walk(NewWalk(), links(t, 5)); err != nil {
		t.Fatalf("an untouched trail: %v", err)
	}
}

// A checkpoint's signature covers its entry's number, its hash and its time,
// and only the key that made it can make it.
func TestCheckpointSignature(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	keys := map[string]ed25519.PublicKey{"k1": pub}
	cp := Checkpoint{Tenant: "acme", Seq: 5, Hash: links(t, 5)[4].Hash, At: time.Now().UTC()}
	cp.Sign(key, "k1")
	if err := cp.Verify(keys); err != nil {
		t.Fatal(err)
	}
	moved := cp
	moved.Seq = 4
	if err := moved.Verify(keys); !errors.Is(err, ErrSignature) {
		t.Fatalf("a checkpoint for another entry: got %v", err)
	}
	if err := cp.Verify(map[string]ed25519.PublicKey{}); !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("a key nobody published: got %v", err)
	}
}

// A trail rewritten from entry 2 on, with every hash worked out again, walks
// as if nothing happened. The checkpoint signed before the rewrite doesn't.
func TestCheckpointCatchesARewrite(t *testing.T) {
	trail := links(t, 5)
	cp := Checkpoint{Seq: 5, Hash: trail[4].Hash}
	prev := trail[0].Hash
	for i := 1; i < len(trail); i++ {
		body, _ := Encode(Entry{Seq: trail[i].Seq, Action: "monitor.paused"})
		trail[i] = Link{Seq: trail[i].Seq, Prev: prev, Hash: Hash(prev, body), Entry: body}
		prev = trail[i].Hash
	}
	if err := walk(NewWalk(), trail); err != nil {
		t.Fatalf("the rewrite should fool a bare chain: %v", err)
	}
	var broken *Break
	if err := walk(NewWalk(cp), trail); !errors.As(err, &broken) || broken.Seq != 5 {
		t.Fatalf("got %v, want the checkpoint to catch it at entry 5", err)
	}
}
