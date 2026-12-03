package storesvc

import (
	"errors"
	"strings"
	"testing"
)

func TestParseArgsAccepts(t *testing.T) {
	for _, name := range []string{"personal", "work"} {
		got, err := ParseArgs([]string{"serve", name})
		if err != nil {
			t.Fatalf("ParseArgs(serve %s): %v", name, err)
		}
		if got != name {
			t.Errorf("ParseArgs(serve %s) = %q", name, got)
		}
	}
}

func TestParseArgsRefuses(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want error
	}{
		{"nil", nil, errArgCount},
		{"empty", []string{}, errArgCount},
		{"missing name", []string{"serve"}, errArgCount},
		{"extra arg", []string{"serve", "personal", "x"}, errArgCount},
		{"long flag", []string{"serve", "--x"}, errFlag},
		{"help", []string{"-h"}, errFlag},
		{"dash", []string{"serve", "-"}, errFlag},
		{"flag as verb", []string{"-serve", "personal"}, errFlag},
		{"flag after name", []string{"serve", "personal", "-x"}, errFlag},
		{"dotdot path", []string{"serve", "../personal"}, errStore},
		{"abs path", []string{"serve", "/etc"}, errStore},
		{"case variant", []string{"serve", "Personal"}, errStore},
		{"empty name", []string{"serve", ""}, errStore},
		{"newline", []string{"serve", "personal\n"}, errStore},
		{"dotdot", []string{"serve", ".."}, errStore},
		{"unknown name", []string{"serve", "other"}, errStore},
		{"wrong verb", []string{"run", "personal"}, errVerb},
		{"verb case", []string{"Serve", "personal"}, errVerb},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseArgs(tt.args)
			if err == nil {
				t.Fatalf("ParseArgs(%q) = %q, want error", tt.args, got)
			}
			if got != "" {
				t.Errorf("store = %q on error, want empty", got)
			}
			if !errors.Is(err, tt.want) {
				t.Errorf("ParseArgs(%q) error = %v, want %v", tt.args, err, tt.want)
			}
		})
	}
}

func TestParseArgsErrorsDistinct(t *testing.T) {
	errs := []error{errArgCount, errFlag, errVerb, errStore}
	seen := map[string]bool{}
	for _, e := range errs {
		if seen[e.Error()] {
			t.Errorf("duplicate error text %q", e)
		}
		seen[e.Error()] = true
	}
}

func TestDecodeRequestAccepts(t *testing.T) {
	tests := []struct {
		name string
		body string
		want Request
	}{
		{"publish", `{"v":1,"op":"publish","fact":"hello\nworld"}`, Request{V: 1, Op: OpPublish, Fact: "hello\nworld"}},
		{"index", `{"v":1,"op":"index"}`, Request{V: 1, Op: OpIndex}},
		{"trailing newline", `{"v":1,"op":"index"}` + "\n", Request{V: 1, Op: OpIndex}},
		{"trailing spaces", `{"v":1,"op":"index"}  `, Request{V: 1, Op: OpIndex}},
		{"unicode fact", `{"v":1,"op":"publish","fact":"héllo ✓"}`, Request{V: 1, Op: OpPublish, Fact: "héllo ✓"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodeRequest(strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// padded returns a valid publish request body of exactly n bytes.
func padded(n int) string {
	const head = `{"v":1,"op":"publish","fact":"`
	const tail = `"}`
	return head + strings.Repeat("a", n-len(head)-len(tail)) + tail
}

func TestDecodeRequestRefuses(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"empty", ``},
		{"whitespace only", ` `},
		{"unknown op", `{"v":1,"op":"delete"}`},
		{"empty op", `{"v":1,"op":""}`},
		{"op case", `{"v":1,"op":"Publish","fact":"x"}`},
		{"missing op", `{"v":1}`},
		{"missing v", `{"op":"index"}`},
		{"v zero", `{"v":0,"op":"index"}`},
		{"v 2", `{"v":2,"op":"index"}`},
		{"v string", `{"v":"1","op":"index"}`},
		{"v float", `{"v":1.5,"op":"index"}`},
		{"unknown field path", `{"v":1,"op":"index","path":"/x"}`},
		{"unknown field store", `{"v":1,"op":"index","store":"work"}`},
		{"unknown field args", `{"v":1,"op":"index","args":["-x"]}`},
		{"fact on index", `{"v":1,"op":"index","fact":"x"}`},
		{"empty fact on index", `{"v":1,"op":"index","fact":""}`},
		{"fact missing on publish", `{"v":1,"op":"publish"}`},
		{"fact empty on publish", `{"v":1,"op":"publish","fact":""}`},
		{"trailing garbage", `{"v":1,"op":"index"}x`},
		{"trailing object", `{"v":1,"op":"index"}{"v":1,"op":"index"}`},
		{"two objects spaced", `{"v":1,"op":"index"} {"v":1,"op":"index"}`},
		{"array", `[{"v":1,"op":"index"}]`},
		{"string", `"index"`},
		{"number", `1`},
		{"null", `null`},
		{"truncated", `{"v":1,"op":"index"`},
		{"fact wrong type", `{"v":1,"op":"publish","fact":5}`},
		{"invalid utf8 in fact", "{\"v\":1,\"op\":\"publish\",\"fact\":\"ab\xffcd\"}"},
		{"invalid utf8 outside fact", "{\"v\":1,\"op\":\"index\"}\xff"},
		{"one byte over limit", padded(MaxRequest + 1)},
		{"far over limit", padded(MaxRequest * 4)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := DecodeRequest(strings.NewReader(tt.body))
			if err == nil {
				t.Fatalf("DecodeRequest accepted %q as %+v", tt.body[:min(len(tt.body), 80)], got)
			}
			if got != (Request{}) {
				t.Errorf("non-zero request %+v returned with error", got)
			}
		})
	}
}

func TestDecodeRequestLimitBoundary(t *testing.T) {
	body := padded(MaxRequest)
	if len(body) != MaxRequest {
		t.Fatalf("test body is %d bytes", len(body))
	}
	if _, err := DecodeRequest(strings.NewReader(body)); err != nil {
		t.Errorf("exactly MaxRequest bytes refused: %v", err)
	}
}
