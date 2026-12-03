// Package crypt seals a tenant's secrets with keys of its own: envelope
// encryption. A root key never leaves its keeper and never touches data. It
// only wraps data keys, one per tenant, and a data key seals that tenant's
// fields. The crypto is the standard library's. What we design is how the
// keys are arranged.
package crypt

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// A Keeper holds the root keys, and never hands one out. It wraps a data key
// for us, and unwraps it again. In production that's a key service: a
// cloud's KMS, or Vault's transit engine, with its own audit log and its own
// permission for each service. Here it's Local.
type Keeper interface {
	// Current is the root key that wraps every new data key.
	Current() string
	// Wrap seals a data key with the current root key, bound to its owner.
	Wrap(ctx context.Context, owner string, key []byte) (Wrapped, error)
	// Unwrap opens a wrapped data key, for the same owner only.
	Unwrap(ctx context.Context, owner string, w Wrapped) ([]byte, error)
}

// Wrapped is a data key as it's stored: which root key wraps it, and the
// wrapped bytes. It's useless without the keeper.
type Wrapped struct {
	Root string
	Key  []byte
}

// ErrNoRoot is a key wrapped by a root key the keeper doesn't have.
var ErrNoRoot = errors.New("crypt: the keeper has no such root key")

// Local is a keeper that holds its root keys in memory, read from config.
type Local struct {
	current string
	roots   map[string]cipher.AEAD
}

// NewLocal reads root keys written as "r2:<base64>,r1:<base64>": an ID and
// 32 random bytes each. The first one is current, and the others still unwrap.
func NewLocal(spec string) (*Local, error) {
	l := &Local{roots: map[string]cipher.AEAD{}}
	for part := range strings.SplitSeq(spec, ",") {
		id, b64, ok := strings.Cut(strings.TrimSpace(part), ":")
		key, err := base64.StdEncoding.DecodeString(b64)
		if !ok || id == "" || err != nil || len(key) != 32 {
			return nil, fmt.Errorf("crypt: a root key is an ID, a colon and 32 bytes in base64")
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, err
		}
		if l.roots[id], err = cipher.NewGCMWithRandomNonce(block); err != nil {
			return nil, err
		}
		if l.current == "" {
			l.current = id
		}
	}
	return l, nil
}

func (l *Local) Current() string { return l.current }

func (l *Local) Wrap(_ context.Context, owner string, key []byte) (Wrapped, error) {
	return Wrapped{Root: l.current, Key: l.roots[l.current].Seal(nil, nil, key, []byte(owner))}, nil
}

func (l *Local) Unwrap(_ context.Context, owner string, w Wrapped) ([]byte, error) {
	root, ok := l.roots[w.Root]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoRoot, w.Root)
	}
	return root.Open(nil, nil, w.Key, []byte(owner))
}
