// Package rpctest proves that a service's handlers were built with the kit.
package rpctest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// methods returns every RPC of a proto package. Every generated file registers
// itself, so the contract is there to walk.
func methods(t *testing.T, pkg string) []protoreflect.MethodDescriptor {
	t.Helper()
	var all []protoreflect.MethodDescriptor
	walk := func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			svc := file.Services().Get(i)
			for j := range svc.Methods().Len() {
				all = append(all, svc.Methods().Get(j))
			}
		}
		return true
	}
	protoregistry.GlobalFiles.RangeFilesByPackage(protoreflect.FullName(pkg), walk)
	if len(all) == 0 {
		t.Fatalf("no RPCs in %s: does the test import its generated code?", pkg)
	}
	return all
}

// procedure is the path a method is served on, like "/pulse.identity.v1.AuthService/LogIn".
func procedure(method protoreflect.MethodDescriptor) string {
	return fmt.Sprintf("/%s/%s", method.Parent().FullName(), method.Name())
}

// call sends an empty request for a method to h, with a token when there is
// one, and returns the code of the error it got, "ok" without one, and what
// came back. A stream is asked the way Connect asks: the request in an
// envelope, and an error in the last frame of the answer. A stream that's let
// through is left after a moment.
func call(
	h http.Handler, method protoreflect.MethodDescriptor, token string, caller ...string,
) (code, body string) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	payload, contentType := []byte("{}"), "application/json"
	if method.IsStreamingServer() || method.IsStreamingClient() {
		payload = append([]byte{0, 0, 0, 0, byte(len(payload))}, payload...)
		contentType = "application/connect+json"
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, procedure(method), bytes.NewReader(payload))
	req.Header.Set("Content-Type", contentType)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if len(caller) > 0 {
		req.Header.Set("Pulse-Caller", caller[0])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body = rec.Body.String()
	var answer struct {
		Code  string `json:"code"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	switch frames := rec.Body.Bytes(); {
	case contentType == "application/json" && rec.Code != http.StatusOK:
		_ = json.Unmarshal(frames, &answer)
		return answer.Code, body
	case contentType != "application/json":
		// Frames: a flag byte, a length, and the message. The last one says how it ended.
		for len(frames) >= 5 {
			n := int(binary.BigEndian.Uint32(frames[1:5]))
			if frames[0]&2 != 0 && len(frames) >= 5+n {
				_ = json.Unmarshal(frames[5:5+n], &answer)
			}
			frames = frames[min(5+n, len(frames)):]
		}
		return cmp.Or(answer.Error.Code, "ok"), body
	}
	return "ok", body
}

// RequireToken calls every RPC of a proto package on h, with no token, and fails
// unless each one answers unauthenticated. The rare call that's meant to be open
// is listed in public by its path, like "/pulse.identity.v1.SomeService/Method".
func RequireToken(t *testing.T, h http.Handler, pkg string, public ...string) {
	t.Helper()
	var procedures []string
	byPath := map[string]protoreflect.MethodDescriptor{}
	for _, method := range methods(t, pkg) {
		procedures = append(procedures, procedure(method))
		byPath[procedure(method)] = method
	}
	for _, p := range public {
		if !slices.Contains(procedures, p) {
			t.Errorf("%s is listed as public, and the contract has no such call", p)
		}
	}
	for _, procedure := range procedures {
		t.Run(strings.TrimPrefix(procedure, "/"), func(t *testing.T) {
			// A handler that panics here got further than it ever should have.
			defer func() {
				if p := recover(); p != nil {
					t.Fatalf("ran without a token, and panicked: %v", p)
				}
			}()
			code, body := call(h, byPath[procedure], "")

			refused := code == "unauthenticated"
			switch open := slices.Contains(public, procedure); {
			case !refused && !open:
				t.Fatalf("answered %s without a token: %s", code, strings.TrimSpace(body))
			case refused && open:
				t.Fatal("is listed as public, and still asks for a token")
			}
		})
	}
}

// Matrix calls every RPC of a proto package on h once for each built-in role,
// and once for somebody with no permissions at all. A call must be refused
// exactly when its contract asks for a permission the caller doesn't have.
// An RPC whose contract doesn't say who may call it fails the test by name.
// The tokens are signed by tokens, so h has to trust its keys.
func Matrix(t *testing.T, h http.Handler, tokens *authn.Signer, pkg string) {
	t.Helper()
	callers := append(slices.Clone(authz.Roles), "nobody")
	table := fmt.Sprintf("\n%-40s %-15s %s", "", "requires", strings.Join(callers, "  "))
	for _, method := range methods(t, pkg) {
		name := strings.TrimPrefix(procedure(method), "/"+pkg+".")
		rule, ok := authz.RuleOf(method)
		switch {
		case !ok:
			t.Errorf("%s: the contract doesn't say who may call it", name)
			continue
		case rule.Permission != "" && !authz.Known(rule.Permission) &&
			!slices.Contains(authz.Staff, rule.Permission):
			t.Errorf("%s requires %q, and Pulse has no such permission", name, rule.Permission)
			continue
		}
		row := fmt.Sprintf("\n%-40s %-15s", name, rule.Permission)
		for _, caller := range callers {
			perms, _ := authz.BuiltIn(caller) // nothing, for nobody
			token, err := tokens.Sign(authn.Claims{
				Tenant: uuid.NewV7(), Subject: uuid.NewV7().String(), Permissions: perms,
			})
			if err != nil {
				t.Fatal(err)
			}
			code, body := call(h, method, token)
			// Refused by the kit, for the permission the contract names. What the
			// handler answers once it runs is its own business.
			refused := code == "permission_denied" && rule.Permission != "" &&
				strings.Contains(body, rule.Permission)
			if len(rule.Callers) > 0 {
				refused = code == "unauthenticated" // a person's token is no service's
			}
			may := len(rule.Callers) == 0 &&
				(rule.Permission == "" || slices.Contains(perms, rule.Permission))
			if refused == may {
				t.Errorf("%s as %s: refused is %v (%s %s)", name, caller, refused, code,
					strings.TrimSpace(body))
			}
			row += fmt.Sprintf(" %-*s", len(caller)+1, map[bool]string{true: "yes", false: "-"}[!refused])
		}
		table += row
	}
	if !t.Failed() {
		t.Log(table)
	}
}

// StaffMatrix calls every RPC of a proto package that asks for a staff
// permission, once for each staff role, with a token that admin signs. A call
// must be refused exactly when the role doesn't have the permission. The
// tokens are signed by staff, so h has to trust its keys.
func StaffMatrix(t *testing.T, h http.Handler, staff *authn.Signer, pkg string) {
	t.Helper()
	table := fmt.Sprintf("\n%-40s %-22s %s", "", "requires", strings.Join(authz.StaffRoles, "  "))
	for _, method := range methods(t, pkg) {
		rule, _ := authz.RuleOf(method)
		if !authz.IsStaff(rule.Permission) {
			continue
		}
		name := strings.TrimPrefix(procedure(method), "/"+pkg+".")
		row := fmt.Sprintf("\n%-40s %-22s", name, rule.Permission)
		for _, role := range authz.StaffRoles {
			perms, _ := authz.StaffRole(role)
			token, err := staff.Sign(authn.Claims{
				Subject: authn.StaffSubject + uuid.NewV7().String(), Name: role, Permissions: perms,
			})
			if err != nil {
				t.Fatal(err)
			}
			code, body := call(h, method, token)
			refused := code == "permission_denied" && strings.Contains(body, rule.Permission)
			if may := slices.Contains(perms, rule.Permission); refused == may {
				t.Errorf("%s as %s: refused is %v (%s %s)", name, role, refused, code,
					strings.TrimSpace(body))
			}
			row += fmt.Sprintf(" %-*s", len(role)+1, map[bool]string{true: "yes", false: "-"}[!refused])
		}
		table += row
	}
	if !t.Failed() {
		t.Log(table)
	}
}

// Services is every one of our services, each with a new key, by name.
func Services() map[string]*authn.Service {
	all := map[string]*authn.Service{}
	for _, name := range []string{"gateway", "identity", "monitor", "prober", "billing", "entitlements",
		"metering", "notify", "audit", "analytics", "admin"} {
		all[name] = authn.NewService(name, authn.NewKey())
	}
	return all
}

// Trusting returns Callers that know the public keys of these services.
func Trusting(services map[string]*authn.Service) *authn.Callers {
	return authn.NewCallers(func(name string) authn.KeySource { return services[name].Keys() })
}

// Callers calls every RPC of a proto package that names its callers once as
// each of our services, and once as a stranger who signs as the first service
// it names with a key of its own. A call must get through exactly when its
// contract names the service. h has to trust the services' keys (Trusting).
func Callers(t *testing.T, h http.Handler, services map[string]*authn.Service, pkg string) {
	t.Helper()
	names := slices.Sorted(maps.Keys(services))
	var table string
	audience := strings.Split(pkg, ".")[1] // pulse.notify.v1 is for notify
	for _, method := range methods(t, pkg) {
		rule, _ := authz.RuleOf(method)
		if len(rule.Callers) == 0 {
			continue
		}
		name := strings.TrimPrefix(procedure(method), "/"+pkg+".")
		var through, refused []string
		for _, who := range names {
			token, err := services[who].Sign(audience)
			if err != nil {
				t.Fatal(err)
			}
			code, body := call(h, method, "", token)
			passed := code != "permission_denied" && code != "unauthenticated"
			if may := slices.Contains(rule.Callers, who); passed != may {
				t.Errorf("%s as %s: let through is %v (%s %s)", name, who, passed, code,
					strings.TrimSpace(body))
			}
			if passed {
				through = append(through, who)
			} else {
				refused = append(refused, who)
			}
		}
		forged, _ := authn.NewService(rule.Callers[0], authn.NewKey()).Sign(audience)
		if code, _ := call(h, method, "", forged); code != "unauthenticated" {
			t.Errorf("%s: a stranger signing as %s got %s", name, rule.Callers[0], code)
		}
		table += fmt.Sprintf("\n%s lets in %s, and refuses %d others and a stranger",
			name, strings.Join(through, " and "), len(refused))
	}
	if !t.Failed() {
		t.Log(table)
	}
}
