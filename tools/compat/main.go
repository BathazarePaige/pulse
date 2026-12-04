// Command compat compares the public contract with the one we last released,
// and fails on whatever would break a client written against the old one: an
// operation that's gone, a field gone from an answer, or a field that a
// request didn't need and now must have. Anything added is fine.
//
//	go run ./tools/compat released.yaml api/openapi.yaml
package main

import (
	"fmt"
	"os"
	"slices"
	"sort"

	"github.com/getkin/kin-openapi/openapi3"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: compat released.yaml api/openapi.yaml")
		os.Exit(2)
	}
	was, is := load(os.Args[1]), load(os.Args[2])
	broken := compare(was, is)
	for _, b := range broken {
		fmt.Println("breaking:", b)
	}
	if len(broken) > 0 {
		os.Exit(1)
	}
	fmt.Println("the contract keeps every promise the last release made")
}

func load(path string) *openapi3.T {
	doc, err := openapi3.NewLoader().LoadFromFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "compat:", err)
		os.Exit(2)
	}
	return doc
}

// compare lists what a client of was would find broken in is.
func compare(was, is *openapi3.T) []string {
	var broken []string
	for _, path := range was.Paths.InMatchingOrder() {
		for method, old := range was.Paths.Value(path).Operations() {
			item := is.Paths.Value(path)
			var now *openapi3.Operation
			if item != nil {
				now = item.GetOperation(method)
			}
			if now == nil {
				broken = append(broken, fmt.Sprintf("%s %s is gone", method, path))
				continue
			}
			op := old.OperationID
			// Every field an answer had, it still has.
			for code, res := range old.Responses.Map() {
				if res.Value == nil || now.Responses.Value(code) == nil {
					continue
				}
				after := now.Responses.Value(code).Value
				gone := missing(fields(body(res.Value.Content)), fields(body(after.Content)))
				for _, f := range gone {
					broken = append(broken, fmt.Sprintf("%s: the %s answer lost %s", op, code, f))
				}
			}
			// And a request needs nothing it didn't need before.
			if now.RequestBody != nil && now.RequestBody.Value != nil {
				var before []string
				if old.RequestBody != nil && old.RequestBody.Value != nil {
					before = required(body(old.RequestBody.Value.Content))
				}
				for _, f := range missing(required(body(now.RequestBody.Value.Content)), before) {
					broken = append(broken, fmt.Sprintf("%s: a request now needs %s", op, f))
				}
			}
		}
	}
	sort.Strings(broken)
	return broken
}

// body is the JSON schema of a request or an answer, or nil.
func body(content openapi3.Content) *openapi3.Schema {
	for _, media := range []string{"application/json", "application/problem+json"} {
		if mt := content.Get(media); mt != nil && mt.Schema != nil {
			return mt.Schema.Value
		}
	}
	return nil
}

// fields is every field a schema can hold, by its path: id, checks[].status.
func fields(s *openapi3.Schema) []string {
	var all []string
	var walk func(prefix string, s *openapi3.Schema, depth int)
	walk = func(prefix string, s *openapi3.Schema, depth int) {
		if s == nil || depth > 8 {
			return
		}
		if s.Items != nil {
			walk(prefix+"[]", s.Items.Value, depth+1)
		}
		for _, sub := range s.AllOf {
			walk(prefix, sub.Value, depth+1)
		}
		for name, p := range s.Properties {
			path := name
			if prefix != "" {
				path = prefix + "." + name
			}
			all = append(all, path)
			walk(path, p.Value, depth+1)
		}
	}
	walk("", s, 0)
	return all
}

// required is the fields a request must send.
func required(s *openapi3.Schema) []string {
	if s == nil {
		return nil
	}
	return s.Required
}

// missing is what's in want and not in have.
func missing(want, have []string) []string {
	var out []string
	for _, w := range want {
		if !slices.Contains(have, w) {
			out = append(out, w)
		}
	}
	return out
}
