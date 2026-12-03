package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/internal/audit"
	"github.com/dev-marker/pulse/internal/audit/migrations"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// An export checks out with the customer's own copy of the tool, offline,
// and one character changed anywhere in it doesn't.
func TestExportVerifiesOffline(t *testing.T) {
	key := authn.NewKey()
	signer := audit.NewSigner(key)
	s := audit.NewStore(pgtest.Open(t, "audit", migrations.FS), signer)
	org := uuid.NewV7()
	ctx := tenant.With(t.Context(), org)
	for _, action := range []string{"member.role_changed", "api_key.created", "monitor.deleted"} {
		payload, _ := proto.Marshal(&auditv1.Recorded{
			Action: action, Actor: &auditv1.Party{Kind: "person", Id: "grace", Name: "grace@acme.test"},
		})
		e := events.Event{
			ID: uuid.NewV7(), Type: events.MonitorAudit, Tenant: org, Time: time.Now(), Payload: payload,
		}
		err := tenant.InTx(ctx, s.DB(), func(tx pgx.Tx) error { return s.Handle(ctx, tx, e) })
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Checkpoint(ctx); err != nil {
		t.Fatal(err)
	}
	var file bytes.Buffer
	err := s.Export(ctx, time.Time{}, time.Now().Add(time.Hour), func(line []byte) error {
		file.Write(append(line, '\n'))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keys := map[string]map[string]string{"keys": {}}
	for id, pub := range signer.Keys() {
		keys["keys"][id] = base64.StdEncoding.EncodeToString(pub)
	}
	published, _ := json.Marshal(keys)
	keyFile, export := filepath.Join(dir, "keys.json"), filepath.Join(dir, "acme.jsonl")
	write := func(b []byte) {
		if err := os.WriteFile(export, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(keyFile, published, 0o600)
	write(file.Bytes())
	if err := verify([]string{"-keys", keyFile, export}); err != nil {
		t.Fatalf("our own export: %v", err)
	}
	write(bytes.Replace(file.Bytes(), []byte("grace@"), []byte("grade@"), 1))
	err = verify([]string{"-keys", keyFile, export})
	if err == nil || !strings.Contains(err.Error(), "entry 1") {
		t.Fatalf("one character changed: got %v, want entry 1 to fail", err)
	}
	// And a key that isn't Pulse's proves nothing.
	other, _, _ := ed25519.GenerateKey(nil)
	for id := range keys["keys"] {
		keys["keys"][id] = base64.StdEncoding.EncodeToString(other)
	}
	published, _ = json.Marshal(keys)
	_ = os.WriteFile(keyFile, published, 0o600)
	write(file.Bytes())
	if err := verify([]string{"-keys", keyFile, export}); err == nil {
		t.Fatal("a checkpoint checked with somebody else's key")
	}
}
