package password

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// The tests hash with tiny parameters, so they run in milliseconds.
var cheap = Params{Memory: 64, Time: 1, Threads: 1}

func TestHashAndVerify(t *testing.T) {
	h := New(cheap, 2)
	ctx := t.Context()
	hash, err := h.Hash(ctx, "correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("the hash doesn't say how it was made: %s", hash)
	}
	again, _ := h.Hash(ctx, "correct-horse-battery")
	if again == hash {
		t.Fatal("the same password hashed to the same string twice: no salt")
	}

	// The same hash with the first character of its key changed.
	key := strings.LastIndex(hash, "$") + 1
	tampered := hash[:key] + "A" + hash[key+1:]
	if hash[key] == 'A' {
		tampered = hash[:key] + "B" + hash[key+1:]
	}

	tests := []struct {
		name, hash, password string
		want                 bool
		err                  error
	}{
		{"the right password", hash, "correct-horse-battery", true, nil},
		{"the wrong password", hash, "correct-horse-batterx", false, nil},
		{"an empty password", hash, "", false, nil},
		{"a tampered hash", tampered, "correct-horse-battery", false, nil},
		{"not a hash at all", "correct-horse-battery", "correct-horse-battery", false, ErrMalformed},
		{"another algorithm", "$2a$10$N9qo8uLOickgx2ZMRZoMye", "x", false, ErrMalformed},
		{"zero passes", "$argon2id$v=19$m=64,t=0,p=1$c2FsdA$a2V5", "x", false, ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ok, err := h.Verify(ctx, tt.hash, tt.password)
			if ok != tt.want || !errors.Is(err, tt.err) {
				t.Fatalf("got %v, %v, want %v, %v", ok, err, tt.want, tt.err)
			}
		})
	}
}

// A hash made with yesterday's parameters still verifies, and asks to be made again.
func TestNeedsRehash(t *testing.T) {
	old, today := New(cheap, 1), New(Params{Memory: 128, Time: 2, Threads: 1}, 1)
	hash, _ := old.Hash(t.Context(), "correct-horse-battery")

	if ok, err := today.Verify(t.Context(), hash, "correct-horse-battery"); !ok || err != nil {
		t.Fatalf("an old hash stopped working: %v, %v", ok, err)
	}
	if !today.NeedsRehash(hash) || old.NeedsRehash(hash) {
		t.Fatal("only a hash with other parameters than today's needs a rehash")
	}
	fresh, _ := today.Hash(t.Context(), "correct-horse-battery")
	if today.NeedsRehash(fresh) {
		t.Fatal("a hash made today needs a rehash already")
	}
}

// With every slot taken, a caller waits its turn, and gives up when its time runs out.
func TestAtMostSoManyAtOnce(t *testing.T) {
	h := New(cheap, 1)
	h.slots <- struct{}{} // somebody else is hashing

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := h.Hash(ctx, "correct-horse-battery"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want the caller to give up", err)
	}
	<-h.slots // they're done
	if _, err := h.Hash(t.Context(), "correct-horse-battery"); err != nil {
		t.Fatalf("a free slot wasn't used: %v", err)
	}
}

// One hash with the parameters we ship: what a login costs us, and a guess costs an attacker.
func BenchmarkHash(b *testing.B) {
	h := New(Default, 1)
	for b.Loop() {
		if _, err := h.Hash(b.Context(), "correct-horse-battery"); err != nil {
			b.Fatal(err)
		}
	}
}
