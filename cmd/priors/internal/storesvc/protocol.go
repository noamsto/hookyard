// Package storesvc is the privileged store service: the wire protocol a
// client speaks to it and the argv grammar that selects which store it
// serves. Everything here is input validation for an entry point that runs
// with the store's identity, so anything outside the grammar is refused.
package storesvc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

// MaxRequest is the largest request body the service reads, in bytes.
const MaxRequest = 64 << 10

// protocolVersion is the only request version the service speaks.
const protocolVersion = 1

// The operations a request may name.
const (
	OpPublish = "publish"
	OpIndex   = "index"
)

// Request is one client request: a single JSON object. The store is fixed
// by the service's argv, never by the request, so it carries no path, flag
// or option.
type Request struct {
	V    int    `json:"v"`
	Op   string `json:"op"`
	Fact string `json:"fact,omitempty"`
}

// Response is the single JSON object the service answers with. Refused
// reports a policy refusal and Failed a machinery failure; Outcome, Path,
// Warning and Reports describe a success.
type Response struct {
	Outcome string   `json:"outcome,omitempty"`
	Path    string   `json:"path,omitempty"`
	Warning string   `json:"warning,omitempty"`
	Reports []string `json:"reports,omitempty"`
	Refused string   `json:"refused,omitempty"`
	Failed  string   `json:"failed,omitempty"`
}

var (
	errArgCount = errors.New("expected exactly: serve <store>")
	errFlag     = errors.New("flags are not accepted")
	errVerb     = errors.New("unknown verb, only serve is accepted")
	errStore    = errors.New("unknown store, expected personal or work")
)

// ParseArgs validates the arguments that follow `priors store` and returns
// the store to serve. It accepts exactly ["serve", "personal"] or
// ["serve", "work"]; every other shape is refused, with an error that
// names the class of the refusal and never echoes the offending word.
func ParseArgs(args []string) (string, error) {
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			return "", errFlag
		}
	}
	if len(args) != 2 {
		return "", fmt.Errorf("%w (got %d args)", errArgCount, len(args))
	}
	if args[0] != "serve" {
		return "", errVerb
	}
	switch args[1] {
	case "personal", "work":
		return args[1], nil
	}
	return "", errStore
}

// DecodeRequest reads one request from r. It reads at most MaxRequest
// bytes, then decodes strictly: exactly one JSON object with no unknown
// fields and no trailing data, v equal to 1, op one of OpPublish or
// OpIndex, and fact valid UTF-8, required and non-empty for publish and
// forbidden for index. On any error it returns the zero Request.
func DecodeRequest(r io.Reader) (Request, error) {
	body, err := io.ReadAll(io.LimitReader(r, MaxRequest+1))
	if err != nil {
		return Request{}, fmt.Errorf("read request: %w", err)
	}
	if len(body) > MaxRequest {
		return Request{}, fmt.Errorf("request exceeds %d bytes", MaxRequest)
	}
	// encoding/json silently replaces invalid UTF-8 with U+FFFD, so the
	// check has to run on the raw bytes.
	if !utf8.Valid(body) {
		return Request{}, errors.New("request is not valid UTF-8")
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	// Fact is a pointer so an explicit empty fact on index is told apart
	// from an absent one.
	var in struct {
		V    int     `json:"v"`
		Op   string  `json:"op"`
		Fact *string `json:"fact"`
	}
	if err := dec.Decode(&in); err != nil {
		return Request{}, fmt.Errorf("decode request: %w", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Request{}, errors.New("request has trailing data after the object")
	}

	req := Request{V: in.V, Op: in.Op}
	if in.Fact != nil {
		req.Fact = *in.Fact
	}
	if req.V != protocolVersion {
		return Request{}, fmt.Errorf("unsupported request version %d", req.V)
	}
	switch req.Op {
	case OpPublish:
		if req.Fact == "" {
			return Request{}, errors.New("publish requires a non-empty fact")
		}
	case OpIndex:
		if in.Fact != nil {
			return Request{}, errors.New("index takes no fact")
		}
	default:
		return Request{}, fmt.Errorf("unknown op %q", req.Op)
	}
	return req, nil
}
