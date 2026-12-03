// Package paging is how every list in Pulse comes in pages: a size with a
// default and a cap, and a token that says where the next page starts.
package paging

import (
	"encoding/base64"
	"errors"
	"fmt"
	"uuid"
)

// How many rows a page has when the caller doesn't say, and the most it can have.
const (
	DefaultSize = 20
	MaxSize     = 100
)

// ErrToken is a page token we didn't give out.
var ErrToken = errors.New("that cursor isn't one we gave out")

// Size is how many rows a page holds: DefaultSize for zero, and an error
// for anything below one or above MaxSize.
func Size(n int32) (int, error) {
	switch {
	case n == 0:
		return DefaultSize, nil
	case n < 1 || n > MaxSize:
		return 0, fmt.Errorf("page_size must be between 1 and %d", MaxSize)
	}
	return int(n), nil
}

// version is the first byte of every token, so the day a token needs to say
// more, old ones can still be read.
const version = 1

// Token is the token of the page that starts after the row with this ID.
// It's opaque: callers hand it back, and never build or read one.
func Token(last uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString(append([]byte{version}, last[:]...))
}

// Last reads a token back into the ID of the last row before its page. An
// empty token is the first page, and ok is false.
func Last(token string) (id uuid.UUID, ok bool, err error) {
	if token == "" {
		return id, false, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(b) != 1+len(id) || b[0] != version {
		return id, false, ErrToken
	}
	return uuid.UUID(b[1:]), true, nil
}
