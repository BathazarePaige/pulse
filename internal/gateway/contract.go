package gateway

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"

	"github.com/dev-marker/pulse/api"
)

// contract answers with the OpenAPI document itself, so a client can read
// exactly what we promise.
func (a *API) contract(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	_, _ = w.Write(api.OpenAPI)
}

// loadContract reads the embedded document. A broken one is our bug, and the
// tests find it before anybody else does.
func loadContract() *openapi3.T {
	doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPI)
	if err != nil {
		panic(fmt.Sprintf("api/openapi.yaml: %v", err))
	}
	doc.Servers = nil // a request is matched by its path, wherever we're served
	return doc
}

// checked holds every request to the contract before a handler sees it: its
// parameters, and its body, field by field. The document is the validator, so
// the two can't drift apart.
func checked(doc *openapi3.T) api.MiddlewareFunc {
	router, err := legacy.NewRouter(doc)
	if err != nil {
		panic(fmt.Sprintf("api/openapi.yaml: %v", err))
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := validate(router, r); err != nil {
				answer(w, r, invalidRequest, "the request doesn't match the contract", func(p *api.Problem) {
					fields := fieldsOf("", err)
					p.Errors = &fields
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// validate checks a request against the operation it's for. Every problem is
// reported at once, not only the first.
func validate(router routers.Router, r *http.Request) error {
	route, params, err := router.FindRoute(r)
	if err != nil {
		return err
	}
	return openapi3filter.ValidateRequest(r.Context(), &openapi3filter.RequestValidationInput{
		Request: r, PathParams: params, Route: route,
		Options: &openapi3filter.Options{
			MultiError:         true,
			AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, // who's calling is ours to decide
		},
	})
}

// fieldsOf turns what the validator found into a field, and what's wrong with it.
func fieldsOf(field string, err error) []api.FieldError {
	switch e := err.(type) {
	case openapi3.MultiError:
		var all []api.FieldError
		for _, one := range e {
			all = append(all, fieldsOf(field, one)...)
		}
		return all
	case *openapi3filter.RequestError:
		switch {
		case e.Parameter != nil:
			field = e.Parameter.Name
		case e.RequestBody != nil && field == "":
			field = "body"
		}
		if e.Err == nil {
			return []api.FieldError{{Field: field, Problem: e.Reason}}
		}
		return fieldsOf(field, e.Err)
	case *openapi3.SchemaError:
		if path := e.JSONPointer(); len(path) > 0 {
			field = strings.Join(path, ".")
		}
		return []api.FieldError{{Field: field, Problem: e.Reason}}
	}
	return []api.FieldError{{Field: field, Problem: err.Error()}}
}

// deprecations adds Deprecation and Sunset headers to every answer of an
// operation the contract marks deprecated. The dates are the contract's.
func deprecations(doc *openapi3.T) api.MiddlewareFunc {
	marked := map[string]http.Header{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if !op.Deprecated {
				continue
			}
			since, err1 := time.Parse(time.DateOnly, fmt.Sprint(op.Extensions["x-deprecated-on"]))
			sunset, err2 := time.Parse(time.DateOnly, fmt.Sprint(op.Extensions["x-sunset"]))
			if err1 != nil || err2 != nil {
				panic(fmt.Sprintf("api/openapi.yaml: %s %s needs its two dates", method, path))
			}
			// Deprecation is a date the way RFC 9745 writes it, and Sunset an HTTP date, RFC 8594.
			marked[method+" "+path] = http.Header{
				"Deprecation": {fmt.Sprintf("@%d", since.Unix())},
				"Sunset":      {sunset.Add(24*time.Hour - time.Second).Format(http.TimeFormat)},
			}
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for name, values := range marked[r.Pattern] {
				w.Header()[name] = values
			}
			next.ServeHTTP(w, r)
		})
	}
}
