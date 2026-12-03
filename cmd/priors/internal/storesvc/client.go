package storesvc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/noamsto/hookyard/cmd/priors/internal/write"
)

// MaxResponse is the largest response the client reads, in bytes.
const MaxResponse = 1 << 20

// callTimeout bounds one call, above the service's serveDeadline.
var callTimeout = 60 * time.Second

// dialRoot is the socket root Call dials under; tests point it at a temp dir.
var dialRoot = socketRoot

// Call sends req to the service for storeID ("personal" or "work") and
// returns its response. An error means no response was read: the socket
// could not be reached, the service closed without replying (its refusals
// before it knows the peer go only to its journal), or the reply was too
// long or malformed. A Response may still carry Refused or Failed.
func Call(ctx context.Context, storeID string, req Request) (Response, error) {
	return call(ctx, filepath.Join(dialRoot(), storeID+".sock"), req)
}

func call(ctx context.Context, path string, req Request) (Response, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Response{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		return Response{}, fmt.Errorf("store service %s: %w", path, err)
	}
	defer func() { _ = c.Close() }()
	conn, ok := c.(*net.UnixConn)
	if !ok {
		return Response{}, fmt.Errorf("store service %s: not a unix connection", path)
	}
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return Response{}, fmt.Errorf("store service %s: %w", path, err)
		}
	}
	// A cancelled ctx unblocks a pending read or write.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	// A service that refuses before reading closes with the request unread,
	// which resets the connection: that is no reply, not a transport fault.
	noReply := fmt.Errorf("store service %s closed without a reply (see its journal)", path)
	closed := func(err error) bool { return errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) }
	if _, err := conn.Write(body); err != nil {
		if closed(err) {
			return Response{}, noReply
		}
		return Response{}, fmt.Errorf("store service %s: sending the request: %w", path, err)
	}
	if err := conn.CloseWrite(); err != nil {
		if closed(err) {
			return Response{}, noReply
		}
		return Response{}, fmt.Errorf("store service %s: %w", path, err)
	}
	reply, err := io.ReadAll(io.LimitReader(conn, MaxResponse+1))
	// The request is sent whole, so the service may have written already.
	if errors.Is(err, os.ErrDeadlineExceeded) {
		if errors.Is(ctx.Err(), context.Canceled) {
			return Response{}, fmt.Errorf("store service %s: the call was cancelled before a reply; the write may or may not have happened (check the checkout's log)", path)
		}
		return Response{}, fmt.Errorf("store service %s did not reply within %gs; the write may or may not have happened (check the checkout's log)", path, callTimeout.Seconds())
	}
	if err != nil && (!closed(err) || len(reply) > 0) {
		return Response{}, fmt.Errorf("store service %s: reading the response: %w", path, err)
	}
	if len(reply) == 0 {
		return Response{}, noReply
	}
	if len(reply) > MaxResponse {
		return Response{}, fmt.Errorf("store service %s: response exceeds %d bytes", path, MaxResponse)
	}
	resp, err := decodeResponse(reply)
	if err != nil {
		return Response{}, fmt.Errorf("store service %s: %w", path, err)
	}
	return resp, nil
}

// decodeResponse decodes exactly one Response object with no unknown fields
// and nothing after it but whitespace.
func decodeResponse(reply []byte) (Response, error) {
	dec := json.NewDecoder(bytes.NewReader(reply))
	dec.DisallowUnknownFields()
	var resp Response
	if err := dec.Decode(&resp); err != nil {
		return Response{}, fmt.Errorf("decode response: %w", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Response{}, errors.New("response has trailing data after the object")
	}
	return resp, nil
}

// PublishVia asks the service for storeID to publish the fact bytes raw. Its
// signature fits write.Deps.Publish once the store id is converted. A
// service refusal is an error matching write.ErrRefusal.
func PublishVia(ctx context.Context, storeID string, raw []byte) (path string, reports []string, warning string, err error) {
	resp, err := do(ctx, storeID, Request{V: protocolVersion, Op: OpPublish, Fact: string(raw)}, "published")
	if err != nil {
		return "", nil, "", err
	}
	return resp.Path, resp.Reports, resp.Warning, nil
}

// IndexVia asks the service for storeID to regenerate and commit its
// checkout's index. A service refusal is an error matching write.ErrRefusal.
func IndexVia(ctx context.Context, storeID string) (Response, error) {
	return do(ctx, storeID, Request{V: protocolVersion, Op: OpIndex}, "indexed")
}

// do calls the service and turns a Refused, Failed or unexpected response
// into an error.
func do(ctx context.Context, storeID string, req Request, outcome string) (Response, error) {
	resp, err := Call(ctx, storeID, req)
	switch {
	case err != nil:
		return Response{}, err
	case resp.Refused != "":
		return Response{}, fmt.Errorf("%w: %s store service: %s", write.ErrRefusal, storeID, resp.Refused)
	case resp.Failed != "":
		return Response{}, fmt.Errorf("%s store service failed: %s", storeID, resp.Failed)
	case resp.Outcome != outcome:
		return Response{}, fmt.Errorf("%s store service answered outcome %q, want %q", storeID, resp.Outcome, outcome)
	}
	return resp, nil
}
