// Package password stores passwords as argon2id hashes, and checks them.
package password

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Params is what one hash costs: how much memory it fills, how many times it
// goes over that memory, and how many threads it uses.
type Params struct {
	Memory  uint32 // in KiB
	Time    uint32
	Threads uint8
}

// Default is the second set that RFC 9106 recommends: 64 MiB, three passes, four threads.
var Default = Params{Memory: 64 * 1024, Time: 3, Threads: 4}

const (
	saltLen = 16 // bytes, random, and new for every password
	keyLen  = 32 // bytes of hash
)

// ErrMalformed means a stored hash isn't one this package wrote.
var ErrMalformed = errors.New("password: malformed hash")

// A Hasher hashes passwords and checks them, a few at a time.
type Hasher struct {
	params Params
	slots  chan struct{} // one for every hash that may run right now
}

// New returns a Hasher that makes new hashes with p, and runs at most atOnce at a time.
func New(p Params, atOnce int) *Hasher {
	return &Hasher{params: p, slots: make(chan struct{}, atOnce)}
}

// Hash returns the hash of password, with a fresh salt and today's parameters.
func (h *Hasher) Hash(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLen)
	rand.Read(salt) // crypto/rand never fails
	key, err := h.key(ctx, password, salt, h.params, keyLen)
	if err != nil {
		return "", err
	}
	return encode(h.params, salt, key), nil
}

// Verify reports whether password is the one behind encoded. It hashes with the
// salt and the parameters that encoded was made with, whatever today's are.
func (h *Hasher) Verify(ctx context.Context, encoded, password string) (bool, error) {
	p, salt, want, err := decode(encoded)
	if err != nil {
		return false, err
	}
	got, err := h.key(ctx, password, salt, p, uint32(len(want)))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// NeedsRehash reports whether encoded was made with other parameters than today's.
func (h *Hasher) NeedsRehash(encoded string) bool {
	p, _, _, err := decode(encoded)
	return err != nil || p != h.params
}

// key runs argon2id once a slot is free. A caller that runs out of time while
// it waits gives up, and never takes the memory.
func (h *Hasher) key(
	ctx context.Context, password string, salt []byte, p Params, n uint32,
) ([]byte, error) {
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return argon2.IDKey([]byte(password), salt, p.Time, p.Memory, p.Threads, n), nil
}

// encode writes a hash the way every argon2 library does: the algorithm, its
// version, the parameters, the salt and the key, with dollar signs between them.
func encode(p Params, salt, key []byte) string {
	b64 := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.Memory, p.Time, p.Threads, b64(salt), b64(key))
}

// decode reads back what encode wrote.
func decode(encoded string) (p Params, salt, key []byte, err error) {
	parts := strings.Split(encoded, "$") // "", argon2id, v=19, m=…,t=…,p=…, salt, key
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return p, nil, nil, ErrMalformed
	}
	_, err = fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.Memory, &p.Time, &p.Threads)
	if err != nil || p.Time == 0 || p.Threads == 0 {
		return p, nil, nil, ErrMalformed
	}
	b64 := base64.RawStdEncoding.DecodeString
	if salt, err = b64(parts[4]); err != nil {
		return p, nil, nil, ErrMalformed
	}
	if key, err = b64(parts[5]); err != nil || len(key) == 0 {
		return p, nil, nil, ErrMalformed
	}
	return p, salt, key, nil
}
