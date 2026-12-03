package chain

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"
)

// A Checkpoint is our signature on one entry of a trail: its number and its
// hash, at a moment. Whoever holds one can tell if anything up to that entry
// was rewritten, even by somebody who recomputed every hash.
type Checkpoint struct {
	Tenant    string    `json:"tenant"`
	Seq       int64     `json:"seq"`
	Hash      Digest    `json:"hash"`
	At        time.Time `json:"at"`
	KeyID     string    `json:"key_id"`
	Signature []byte    `json:"signature"`
}

// message is what's signed: a few lines of text in one fixed order, so there
// is exactly one way to write a checkpoint down.
func (c Checkpoint) message() []byte {
	return fmt.Appendf(nil, "pulse audit checkpoint v1\n%s\n%d\n%x\n%s\n",
		c.Tenant, c.Seq, []byte(c.Hash), c.At.UTC().Format(time.RFC3339Nano))
}

// Sign signs c with key, whose ID is kid.
func (c *Checkpoint) Sign(key ed25519.PrivateKey, kid string) {
	c.KeyID = kid
	c.Signature = ed25519.Sign(key, c.message())
}

var (
	ErrUnknownKey = errors.New("signed with a key we don't know")
	ErrSignature  = errors.New("its signature doesn't match what it says")
)

// Verify checks c's signature with the public key it names, from keys.
func (c Checkpoint) Verify(keys map[string]ed25519.PublicKey) error {
	pub, ok := keys[c.KeyID]
	if !ok {
		return fmt.Errorf("checkpoint for entry %d: %w", c.Seq, ErrUnknownKey)
	}
	if !ed25519.Verify(pub, c.message(), c.Signature) {
		return fmt.Errorf("checkpoint for entry %d: %w", c.Seq, ErrSignature)
	}
	return nil
}
