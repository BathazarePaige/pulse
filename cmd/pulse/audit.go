package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/dev-marker/pulse/api"
	"github.com/dev-marker/pulse/internal/audit/chain"
)

// trail is what a customer's security team does with the trail: read it, a
// page at a time, take a copy, and check the copy without asking us.
func trail(ctx context.Context, args []string) error {
	switch {
	case len(args) > 0 && args[0] == "entries":
		return entries(ctx, args[1:])
	case len(args) > 0 && args[0] == "export":
		return export(ctx)
	case len(args) > 0 && args[0] == "verify":
		return verify(args[1:])
	}
	return errors.New("usage: pulse audit entries|export|verify")
}

// entries prints the trail, newest first, one entry a line.
func entries(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("audit entries", flag.ContinueOnError)
	actor := flags.String("actor", "", "only what this person or key did")
	action := flags.String("action", "", "only this action, or a prefix like monitor.*")
	size := flags.Int("page", 20, "entries to a page")
	if err := flags.Parse(args); err != nil {
		return err
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	params := &api.ListAuditEntriesParams{Limit: size, Actor: some(*actor), Action: some(*action)}
	for pages := 1; ; pages++ {
		res, err := c.ListAuditEntriesWithResponse(ctx, params)
		if err != nil {
			return err
		}
		if res.JSON200 == nil {
			return problem(res.HTTPResponse, res.Body)
		}
		for _, e := range res.JSON200.Entries {
			fmt.Printf("%4d  %s  %-24s %-28s %s\n", e.Seq, e.Time.Format("15:04:05"),
				name(e.Actor), e.Action, name(e.Target))
		}
		if res.JSON200.NextCursor == nil {
			fmt.Printf("pages read: %d\n", pages)
			return nil
		}
		params.Cursor = res.JSON200.NextCursor
	}
}

// name is a party as a person reads it: its name, else its ID.
func name(p api.AuditParty) string {
	if p.Name != nil && *p.Name != "" {
		return *p.Name
	}
	return p.Id
}

func some(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// export writes the whole trail to standard output, as Pulse sends it.
func export(ctx context.Context) error {
	c, err := newClient()
	if err != nil {
		return err
	}
	res, err := c.ExportAuditTrail(ctx, &api.ExportAuditTrailParams{})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		body, _ := io.ReadAll(res.Body)
		return problem(res, body)
	}
	_, err = io.Copy(os.Stdout, res.Body)
	return err
}

// verify checks an export with nothing but the file and the public keys
// Pulse publishes. No network: it trusts nothing we'd say today.
func verify(args []string) error {
	flags := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	keyFile := flags.String("keys", "pulse-audit-keys.json", "Pulse's public keys, as published")
	if err := flags.Parse(args); err != nil || flags.NArg() != 1 {
		return errors.New("usage: pulse audit verify [-keys file] <export>")
	}
	keys, err := readKeys(*keyFile)
	if err != nil {
		return err
	}
	links, cp, err := readExport(flags.Arg(0))
	if err != nil {
		return err
	}
	if cp == nil {
		return errors.New("no checkpoint in this file: nothing we signed covers it")
	}
	if err := cp.Verify(keys); err != nil {
		return err
	}
	walk := chain.Resume(*cp)
	for _, l := range links {
		if err := walk.Next(l); err != nil {
			return err
		}
	}
	if err := walk.Done(); err != nil {
		return err
	}
	fmt.Printf("%d entries: every hash and every link holds\n", walk.Entries)
	fmt.Printf("checkpoint at entry %d, signed %s with key %s: it matches\n",
		cp.Seq, cp.At.Format("2006-01-02 15:04:05"), cp.KeyID)
	return nil
}

// readKeys reads the keys Pulse publishes at /v1/audit/keys.
func readKeys(file string) (map[string]ed25519.PublicKey, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var published struct {
		Keys map[string]string `json:"keys"`
	}
	if err := json.Unmarshal(b, &published); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	keys := map[string]ed25519.PublicKey{}
	for id, k := range published.Keys {
		raw, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("%s: key %s isn't an Ed25519 public key", file, id)
		}
		keys[id] = raw
	}
	return keys, nil
}

// readExport reads an export's lines: the links, in order, and the checkpoint.
func readExport(file string) ([]chain.Link, *chain.Checkpoint, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	var links []chain.Link
	var cp *chain.Checkpoint
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 1; lines.Scan(); n++ {
		var line struct {
			chain.Link
			Checkpoint *chain.Checkpoint `json:"checkpoint"`
		}
		if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
			return nil, nil, fmt.Errorf("line %d: %w", n, err)
		}
		if line.Checkpoint != nil {
			cp = line.Checkpoint
			continue
		}
		links = append(links, line.Link)
	}
	return links, cp, lines.Err()
}
