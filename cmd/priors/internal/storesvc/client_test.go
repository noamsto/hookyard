package storesvc

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/noamsto/hookyard/cmd/priors/internal/write"
)

// shortRoot is a temp socket root short enough for darwin's ~104-byte
// sun_path, set as the client's root for the test.
func shortRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ps")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	old := dialRoot
	dialRoot = func() string { return dir }
	t.Cleanup(func() { dialRoot = old })
	return dir
}

// listen serves one connection on <root>/personal.sock: it reads the
// request to EOF, sends it on got, then writes reply and closes.
func listen(t *testing.T, root string, reply []byte) <-chan string {
	t.Helper()
	ln, err := net.Listen("unix", filepath.Join(root, "personal.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			got <- "accept: " + err.Error()
			return
		}
		defer func() { _ = c.Close() }()
		req, err := io.ReadAll(c)
		if err != nil {
			got <- "read: " + err.Error()
			return
		}
		got <- string(req)
		_, _ = c.Write(reply)
	}()
	return got
}

func TestCallRefused(t *testing.T) {
	root := shortRoot(t)
	got := listen(t, root, []byte(`{"refused":"no"}`+"\n"))
	resp, err := Call(context.Background(), "personal", Request{V: 1, Op: OpIndex})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Refused != "no" {
		t.Errorf("resp = %+v", resp)
	}
	if req := <-got; req != `{"v":1,"op":"index"}` {
		t.Errorf("request = %q", req)
	}
}

func TestIndexViaRefusedIsErrRefusal(t *testing.T) {
	root := shortRoot(t)
	listen(t, root, []byte(`{"refused":"the trust file pins another remote"}`))
	_, err := IndexVia(context.Background(), "personal")
	if !errors.Is(err, write.ErrRefusal) || !strings.Contains(err.Error(), "the trust file pins another remote") {
		t.Errorf("err = %v, want a refusal naming the service's reason", err)
	}
}

func TestPublishViaFailedIsPlainError(t *testing.T) {
	root := shortRoot(t)
	got := listen(t, root, []byte(`{"failed":"secret scanner unavailable"}`))
	_, _, _, err := PublishVia(context.Background(), "personal", []byte("fact\n"))
	if err == nil || errors.Is(err, write.ErrRefusal) || !strings.Contains(err.Error(), "secret scanner unavailable") {
		t.Errorf("err = %v, want a plain failure", err)
	}
	if req := <-got; req != `{"v":1,"op":"publish","fact":"fact\n"}` {
		t.Errorf("request = %q", req)
	}
}

func TestPublishViaPublished(t *testing.T) {
	root := shortRoot(t)
	listen(t, root, []byte(`{"outcome":"published","path":"/s/x.md","warning":"w","reports":["r"]}`))
	path, reports, warning, err := PublishVia(context.Background(), "personal", []byte("fact\n"))
	if err != nil {
		t.Fatal(err)
	}
	if path != "/s/x.md" || warning != "w" || len(reports) != 1 || reports[0] != "r" {
		t.Errorf("got %q %v %q", path, reports, warning)
	}
}

func TestPublishViaWrongOutcome(t *testing.T) {
	root := shortRoot(t)
	listen(t, root, []byte(`{"outcome":"indexed"}`))
	if _, _, _, err := PublishVia(context.Background(), "personal", []byte("fact\n")); err == nil || !strings.Contains(err.Error(), `"indexed"`) {
		t.Errorf("err = %v, want an unexpected-outcome error", err)
	}
}

func TestCallEmptyReply(t *testing.T) {
	root := shortRoot(t)
	listen(t, root, nil)
	_, err := Call(context.Background(), "personal", Request{V: 1, Op: OpIndex})
	want := "store service " + filepath.Join(root, "personal.sock") + " closed without a reply (see its journal)"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

// A service that refuses before reading closes with the request unread,
// which resets the client's connection; that reads as no reply too.
func TestCallClosedUnread(t *testing.T) {
	root := shortRoot(t)
	path := filepath.Join(root, "personal.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		// Wait for the request to arrive, then close with the rest unread.
		_, _ = c.Read(make([]byte, 1))
		_ = c.Close()
	}()
	_, err = Call(context.Background(), "personal", Request{V: 1, Op: OpPublish, Fact: strings.Repeat("x", 4096)})
	want := "store service " + path + " closed without a reply (see its journal)"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func TestCallOversizedReply(t *testing.T) {
	root := shortRoot(t)
	big := `{"failed":"` + strings.Repeat("x", MaxResponse) + `"}`
	listen(t, root, []byte(big))
	if _, err := Call(context.Background(), "personal", Request{V: 1, Op: OpIndex}); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("err = %v, want an oversize error", err)
	}
}

func TestCallStrictDecode(t *testing.T) {
	for name, reply := range map[string]string{
		"unknown field": `{"outcome":"indexed","extra":1}`,
		"two objects":   `{"outcome":"indexed"}{"outcome":"indexed"}`,
		"not json":      `nope`,
	} {
		t.Run(name, func(t *testing.T) {
			root := shortRoot(t)
			listen(t, root, []byte(reply))
			if _, err := Call(context.Background(), "personal", Request{V: 1, Op: OpIndex}); err == nil {
				t.Errorf("reply %q decoded", reply)
			}
		})
	}
}

func TestCallMissingSocket(t *testing.T) {
	root := shortRoot(t)
	path := filepath.Join(root, "personal.sock")
	_, err := Call(context.Background(), "personal", Request{V: 1, Op: OpIndex})
	if err == nil || !strings.HasPrefix(err.Error(), "store service "+path+": ") {
		t.Errorf("err = %v, want one naming %s", err, path)
	}
}

// A service that reads the whole request and never replies may still have
// written: the timeout says the outcome is unknown.
func TestCallTimeoutOutcomeUnknown(t *testing.T) {
	old := callTimeout
	callTimeout = 200 * time.Millisecond
	t.Cleanup(func() { callTimeout = old })
	root := shortRoot(t)
	path := filepath.Join(root, "personal.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		_, _ = io.ReadAll(c)
		<-release
	}()
	_, err = Call(context.Background(), "personal", Request{V: 1, Op: OpIndex})
	want := "store service " + path + " did not reply within 0.2s; the write may or may not have happened (check the checkout's log)"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}
