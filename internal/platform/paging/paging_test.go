package paging

import (
	"errors"
	"testing"
	"uuid"
)

// A size has a default and a cap. A token says where a page starts, and
// anything we didn't make is refused.
func TestPaging(t *testing.T) {
	for _, tt := range []struct {
		asked int32
		want  int
		ok    bool
	}{{0, DefaultSize, true}, {1, 1, true}, {100, 100, true}, {101, 0, false}, {-1, 0, false}} {
		if got, err := Size(tt.asked); got != tt.want || (err == nil) != tt.ok {
			t.Errorf("Size(%d) = %d, %v", tt.asked, got, err)
		}
	}
	id := uuid.NewV7()
	if got, ok, err := Last(Token(id)); got != id || !ok || err != nil {
		t.Fatalf("a token of ours: got %v, %v, %v", got, ok, err)
	}
	if _, ok, err := Last(""); ok || err != nil {
		t.Fatalf("no token is the first page: got %v, %v", ok, err)
	}
	for _, bad := range []string{"%%%", "AQID", Token(id)[:10], "Ag" + Token(id)[2:]} {
		if _, _, err := Last(bad); err != ErrToken {
			t.Errorf("%q: got %v, want ErrToken", bad, err)
		}
	}
}

func TestSeqToken(t *testing.T) {
	seq, ok, err := LastSeq(SeqToken(1234))
	if err != nil || !ok || seq != 1234 {
		t.Fatalf("got %d, %v, %v, want 1234 back", seq, ok, err)
	}
	if _, _, err := LastSeq(Token(uuid.NewV7())); !errors.Is(err, ErrToken) {
		t.Fatalf("an ID's cursor read as a sequence number: %v", err)
	}
}
