// Package rpctest proves that a service's handlers were built with the kit.
package rpctest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// RequireToken calls every RPC of a proto package on h, with no token, and fails
// unless each one answers unauthenticated. The rare call that's meant to be open
// is listed in public by its path, like "/pulse.identity.v1.SomeService/Method".
func RequireToken(t *testing.T, h http.Handler, pkg string, public ...string) {
	t.Helper()
	// Every generated file registers itself, so the contract is there to walk.
	var procedures []string
	walk := func(file protoreflect.FileDescriptor) bool {
		for i := range file.Services().Len() {
			svc := file.Services().Get(i)
			for j := range svc.Methods().Len() {
				method := svc.Methods().Get(j).Name()
				procedures = append(procedures, fmt.Sprintf("/%s/%s", svc.FullName(), method))
			}
		}
		return true
	}
	protoregistry.GlobalFiles.RangeFilesByPackage(protoreflect.FullName(pkg), walk)
	if len(procedures) == 0 {
		t.Fatalf("no RPCs in %s: does the test import its generated code?", pkg)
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
			req := httptest.NewRequest(http.MethodPost, procedure, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			refused := rec.Code == http.StatusUnauthorized
			switch open := slices.Contains(public, procedure); {
			case !refused && !open:
				t.Fatalf("answered %d without a token: %s", rec.Code, strings.TrimSpace(rec.Body.String()))
			case refused && open:
				t.Fatal("is listed as public, and still asks for a token")
			}
		})
	}
}
