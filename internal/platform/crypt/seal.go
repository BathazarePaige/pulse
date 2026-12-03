package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"uuid"
)

// A Field is where a sealed value lives: whose it is, and which table,
// column and row it belongs to. It's sealed in as associated data, so a value
// copied to another row, another column or another tenant doesn't open.
type Field struct {
	Tenant uuid.UUID
	Table  string
	Column string
	Row    string
}

// Platform is the tenant of what belongs to Pulse itself, or to a person,
// and not to any one organization.
var Platform = uuid.Nil()

// ad is the associated data: authenticated with the value, never stored.
func (f Field) ad() []byte {
	return fmt.Appendf(nil, "%s\n%s\n%s\n%s", f.Tenant, f.Table, f.Column, f.Row)
}

// A sealed value is text: the format, the data key's version, and the nonce
// with the ciphertext, in base64. "s1:3:q83vEj…". The format can change
// later, and a value always says which data key opens it.
const format = "s1"

// ErrSealed is a value that isn't ours, or isn't what we sealed: changed,
// copied from somewhere else, or opened with the wrong key.
var ErrSealed = errors.New("crypt: the value doesn't open here")

// Prefix is how every value sealed with one version of a data key starts, so
// a query can find the ones sealed with an older key without opening any.
func Prefix(version int) string {
	return format + ":" + strconv.Itoa(version) + ":"
}

// IsSealed reports whether a stored value is a sealed one.
func IsSealed(v string) bool {
	return strings.HasPrefix(v, format+":")
}

// seal encrypts plain with AES-256-GCM, under one data key. The standard
// library makes a fresh random nonce for every call.
func seal(key []byte, version int, f Field, plain []byte) (string, error) {
	gcm, err := aead(key)
	if err != nil {
		return "", err
	}
	out := gcm.Seal(nil, nil, plain, f.ad())
	return format + ":" + strconv.Itoa(version) + ":" + base64.RawStdEncoding.EncodeToString(out), nil
}

// parse reads which data key a sealed value needs, and its bytes.
func parse(v string) (version int, body []byte, err error) {
	parts := strings.Split(v, ":")
	if len(parts) != 3 || parts[0] != format {
		return 0, nil, fmt.Errorf("%w: not in format %s", ErrSealed, format)
	}
	if version, err = strconv.Atoi(parts[1]); err != nil || version < 1 {
		return 0, nil, fmt.Errorf("%w: no key version", ErrSealed)
	}
	if body, err = base64.RawStdEncoding.DecodeString(parts[2]); err != nil {
		return 0, nil, fmt.Errorf("%w: %v", ErrSealed, err)
	}
	return version, body, nil
}

// open decrypts a value's bytes, and checks them, and where they belong.
func open(key, body []byte, f Field) ([]byte, error) {
	gcm, err := aead(key)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nil, body, f.ad())
	if err != nil {
		return nil, ErrSealed
	}
	return plain, nil
}

func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
