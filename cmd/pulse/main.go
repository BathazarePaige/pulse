// Command pulse is a small tool for the people who run Pulse. pulse token signs an
// internal token, for calling a service by hand. pulse totp prints the code that an
// authenticator app would show right now. pulse target serves a small site for
// checks to visit on a laptop.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/pquerna/otp/totp"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "pulse:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "target" {
		return target(args[1:])
	}
	if len(args) > 0 && args[0] == "receive" {
		return receive(args[1:])
	}
	if len(args) > 0 && args[0] == "dead" {
		return dead(args[1:])
	}
	if len(args) > 0 && args[0] == "lag" {
		return lag(args[1:])
	}
	// What a customer does with an API key.
	if len(args) > 0 && args[0] == "monitors" {
		return monitors(context.Background(), args[1:])
	}
	if len(args) > 0 && args[0] == "create" {
		return create(context.Background(), args[1:])
	}
	if len(args) > 0 && args[0] == "checks" {
		return checks(context.Background(), args[1:])
	}
	if len(args) > 0 && args[0] == "report" {
		return report(context.Background(), args[1:])
	}
	if len(args) > 0 && args[0] == "audit" {
		return trail(context.Background(), args[1:])
	}
	// How long every service keeps each kind of data, and why.
	if len(args) > 0 && args[0] == "retention" {
		return retained(args[1:])
	}
	if len(args) > 1 && args[0] == "prune" {
		return prune(context.Background(), args[1], args[2:])
	}
	// The checks that were stored before analytics was, sent over once.
	if len(args) > 0 && args[0] == "backfill" {
		return backfill(args[1:])
	}
	// Pulse's own numbers, for the people who run it.
	if len(args) > 0 && args[0] == "metrics" {
		return metrics(context.Background(), args[1:])
	}
	if len(args) > 0 && args[0] == "seed" {
		return seed(context.Background())
	}
	if len(args) > 0 && args[0] == "standing" {
		return standing(context.Background())
	}
	// What the people who run Pulse do with a service's data keys.
	if len(args) > 0 && args[0] == "keys" {
		return keys(context.Background(), args[1:])
	}
	if len(args) == 2 && args[0] == "totp" {
		code, err := totp.GenerateCode(args[1], time.Now())
		if err != nil {
			return fmt.Errorf("totp: %w", err)
		}
		fmt.Println(code)
		return nil
	}
	if len(args) == 0 || args[0] != "token" {
		return errors.New("usage: pulse token -tenant <organization id> [-sub <who>] [-can <permissions>]")
	}
	flags := flag.NewFlagSet("token", flag.ContinueOnError)
	org := flags.String("tenant", "", "the organization the token works for")
	sub := flags.String("sub", "operator", "who the token says is calling")
	can := flags.String("can", "", "the permissions the token carries, with commas between them")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}

	// The same setting the gateway reads. Whoever holds this key can sign as anyone.
	key, err := authn.ParseKey(os.Getenv("TOKEN_SIGNING_KEY"))
	if err != nil {
		return fmt.Errorf("TOKEN_SIGNING_KEY: %w", err)
	}
	claims := authn.Claims{Subject: *sub}
	if *can != "" {
		claims.Permissions = strings.Split(*can, ",")
	}
	// A customer's permissions, for a laptop. Staff sign in to admin instead.
	if slices.ContainsFunc(claims.Permissions, authz.IsStaff) {
		return errors.New("pulse token: staff permissions come from admin, and only from admin")
	}
	if *org != "" {
		if claims.Tenant, err = uuid.Parse(*org); err != nil {
			return fmt.Errorf("-tenant: %w", err)
		}
	}
	token, err := authn.NewSigner(key).Sign(claims)
	if err != nil {
		return err
	}
	fmt.Println(token)
	return nil
}
