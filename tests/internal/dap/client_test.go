package dap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAdapter is the "server" end of an in-memory net.Pipe.
type fakeAdapter struct {
	conn net.Conn
	r    *bufio.Reader
}

func (f *fakeAdapter) recv() (*Message, error) { return readMessage(f.r) }

func (f *fakeAdapter) send(m *Message) error {
	b, err := Frame(m)
	if err != nil {
		return err
	}
	_, err = f.conn.Write(b)
	return err
}

func newPair(t *testing.T) (*Client, *fakeAdapter) {
	t.Helper()
	clientSide, serverSide := net.Pipe()
	c := New(clientSide)
	t.Cleanup(func() {
		_ = c.Close()
		_ = serverSide.Close()
	})
	return c, &fakeAdapter{conn: serverSide, r: bufio.NewReader(serverSide)}
}

// serveOnce reads one request and answers it with respond(req).
func serveOnce(f *fakeAdapter, respond func(req *Message) *Message) <-chan error {
	errc := make(chan error, 1)
	go func() {
		req, err := f.recv()
		if err != nil {
			errc <- err
			return
		}
		errc <- f.send(respond(req))
	}()
	return errc
}

func waitErr(t *testing.T, errc <-chan error) {
	t.Helper()
	select {
	case err := <-errc:
		if err != nil {
			t.Fatalf("fake adapter: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fake adapter timed out")
	}
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func pendingLen(c *Client) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// ---------------------------------------------------------------- framing

func TestReadMessage(t *testing.T) {
	body := `{"seq":3,"type":"event","event":"stopped","body":{"reason":"breakpoint"}}`
	tests := []struct {
		name    string
		input   string
		wantErr string // substring; empty = success
		isEOF   bool
		check   func(t *testing.T, m *Message)
	}{
		{
			name:  "valid",
			input: fmt.Sprintf("Content-Length: %d\r\n\r\n%s", len(body), body),
			check: func(t *testing.T, m *Message) {
				if m.Seq != 3 || m.Type != "event" || m.Event != "stopped" {
					t.Fatalf("unexpected message: %+v", m)
				}
				if string(m.Body) != `{"reason":"breakpoint"}` {
					t.Fatalf("body = %s", m.Body)
				}
			},
		},
		{
			name: "case-insensitive header, padding, extra and malformed headers, LF only",
			input: fmt.Sprintf("Content-Type: application/vscode-jsonrpc\nnot-a-header\ncontent-length:   %d  \n\n%s",
				len(body), body),
			check: func(t *testing.T, m *Message) {
				if m.Event != "stopped" {
					t.Fatalf("event = %q", m.Event)
				}
			},
		},
		{name: "missing content-length", input: "Content-Type: x\r\n\r\n{}", wantErr: "without Content-Length"},
		{name: "non-numeric content-length", input: "Content-Length: abc\r\n\r\n{}", wantErr: "bad Content-Length"},
		{name: "too large", input: fmt.Sprintf("Content-Length: %d\r\n\r\n", 64<<20+1), wantErr: "too large"},
		{name: "invalid json body", input: "Content-Length: 5\r\n\r\n{nope", wantErr: "decode message"},
		{name: "eof in headers", input: "Content-Length: 5\r\n", isEOF: true},
		{name: "empty stream", input: "", isEOF: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, err := readMessage(bufio.NewReader(strings.NewReader(tc.input)))
			switch {
			case tc.isEOF:
				if !errors.Is(err, io.EOF) {
					t.Fatalf("want io.EOF, got %v", err)
				}
			case tc.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
			default:
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				tc.check(t, m)
			}
		})
	}
}

func TestReadMessageTruncatedBody(t *testing.T) {
	_, err := readMessage(bufio.NewReader(strings.NewReader("Content-Length: 10\r\n\r\n{}")))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("want ErrUnexpectedEOF, got %v", err)
	}
}

func TestFrameRoundTripMultipleMessages(t *testing.T) {
	msgs := []*Message{
		{Seq: 1, Type: "request", Command: "initialize", Arguments: json.RawMessage(`{"adapterID":"go"}`)},
		{Seq: 2, Type: "response", RequestSeq: 1, Command: "initialize", Success: true, Body: json.RawMessage(`{"supportsConfigurationDoneRequest":true}`)},
		{Seq: 3, Type: "event", Event: "output", Body: json.RawMessage(`{"output":"héllo\n"}`)},
	}
	var stream []byte
	for _, m := range msgs {
		b, err := Frame(m)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(b), "Content-Length: ") {
			t.Fatalf("frame missing header: %q", b)
		}
		stream = append(stream, b...)
	}
	r := bufio.NewReader(strings.NewReader(string(stream)))
	for i, want := range msgs {
		got, err := readMessage(r)
		if err != nil {
			t.Fatalf("msg %d: %v", i, err)
		}
		if got.Seq != want.Seq || got.Type != want.Type || got.Command != want.Command ||
			got.Event != want.Event || got.Success != want.Success || got.RequestSeq != want.RequestSeq ||
			string(got.Body) != string(want.Body) || string(got.Arguments) != string(want.Arguments) {
			t.Fatalf("msg %d mismatch:\n got %+v\nwant %+v", i, got, want)
		}
	}
	if _, err := readMessage(r); !errors.Is(err, io.EOF) {
		t.Fatalf("want EOF after last frame, got %v", err)
	}
}

func TestFrameMarshalError(t *testing.T) {
	if _, err := Frame(&Message{Type: "event", Body: json.RawMessage(`{bad`)}); err == nil {
		t.Fatal("expected marshal error for invalid RawMessage")
	}
}

func TestContains(t *testing.T) {
	tests := []struct {
		list []string
		s    string
		want bool
	}{
		{nil, "x", false},
		{[]string{"stopped", "terminated"}, "terminated", true},
		{[]string{"stopped"}, "Stopped", false},
	}
	for _, tc := range tests {
		if got := contains(tc.list, tc.s); got != tc.want {
			t.Errorf("contains(%v, %q) = %v, want %v", tc.list, tc.s, got, tc.want)
		}
	}
}

// ---------------------------------------------------------------- Call

func TestCallSuccessDecodesBody(t *testing.T) {
	c, f := newPair(t)
	var gotReq *Message
	errc := serveOnce(f, func(req *Message) *Message {
		gotReq = req
		return &Message{Seq: 100, Type: "response", RequestSeq: req.Seq, Command: req.Command,
			Success: true, Body: json.RawMessage(`{"threads":[{"id":1,"name":"main"}]}`)}
	})
	var out struct {
		Threads []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"threads"`
	}
	if err := c.Call(testCtx(t), "threads", map[string]int{"x": 1}, &out); err != nil {
		t.Fatalf("Call: %v", err)
	}
	waitErr(t, errc)
	if gotReq.Type != "request" || gotReq.Command != "threads" || gotReq.Seq != 1 {
		t.Fatalf("unexpected request: %+v", gotReq)
	}
	if string(gotReq.Arguments) != `{"x":1}` {
		t.Fatalf("arguments = %s", gotReq.Arguments)
	}
	if len(out.Threads) != 1 || out.Threads[0].Name != "main" {
		t.Fatalf("decoded body = %+v", out)
	}
}

func TestCallSequenceNumbersIncreaseAndNilArgsOmitted(t *testing.T) {
	c, f := newPair(t)
	for want := 1; want <= 3; want++ {
		var seen int
		var args json.RawMessage
		errc := serveOnce(f, func(req *Message) *Message {
			seen, args = req.Seq, req.Arguments
			return &Message{Type: "response", RequestSeq: req.Seq, Success: true, Body: json.RawMessage(`{"a":1}`)}
		})
		if err := c.Call(testCtx(t), "next", nil, nil); err != nil { // nil out: body ignored
			t.Fatal(err)
		}
		waitErr(t, errc)
		if seen != want {
			t.Fatalf("seq = %d, want %d", seen, want)
		}
		if len(args) != 0 {
			t.Fatalf("nil args should omit arguments, got %s", args)
		}
	}
}

func TestCallErrorResponses(t *testing.T) {
	tests := []struct {
		name    string
		resp    func(req *Message) *Message
		out     any
		wantErr string
	}{
		{
			name: "failure with message",
			resp: func(req *Message) *Message {
				return &Message{Type: "response", RequestSeq: req.Seq, Message: "no such thread"}
			},
			wantErr: "dap: stackTrace: no such thread",
		},
		{
			name: "failure without message",
			resp: func(req *Message) *Message {
				return &Message{Type: "response", RequestSeq: req.Seq}
			},
			wantErr: "dap: stackTrace: request failed",
		},
		{
			name: "body decode error",
			resp: func(req *Message) *Message {
				return &Message{Type: "response", RequestSeq: req.Seq, Success: true, Body: json.RawMessage(`{"StackFrames":"oops"}`)}
			},
			out:     &struct{ StackFrames []int }{},
			wantErr: "dap: decode stackTrace body",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, f := newPair(t)
			errc := serveOnce(f, tc.resp)
			err := c.Call(testCtx(t), "stackTrace", nil, tc.out)
			waitErr(t, errc)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestCallArgsMarshalError(t *testing.T) {
	c, _ := newPair(t)
	err := c.Call(testCtx(t), "launch", make(chan int), nil)
	var ute *json.UnsupportedTypeError
	if !errors.As(err, &ute) {
		t.Fatalf("want UnsupportedTypeError, got %v", err)
	}
	if n := pendingLen(c); n != 0 {
		t.Fatalf("pending leaked: %d", n)
	}
}

func TestCallContextCancelRemovesPending(t *testing.T) {
	c, f := newPair(t)
	got := make(chan *Message, 1)
	go func() { // read the request but never answer
		if m, err := f.recv(); err == nil {
			got <- m
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := c.Call(ctx, "continue", nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Fatal("adapter never received the request")
	}
	if n := pendingLen(c); n != 0 {
		t.Fatalf("pending not cleaned up: %d", n)
	}
}

func TestCallConnectionClosedWhilePending(t *testing.T) {
	c, f := newPair(t)
	go func() {
		if _, err := f.recv(); err == nil {
			_ = f.conn.Close() // adapter dies mid-request
		}
	}()
	err := c.Call(testCtx(t), "evaluate", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "connection closed") || !errors.Is(err, io.EOF) {
		t.Fatalf("want connection closed wrapping io.EOF, got %v", err)
	}
	if err := c.Call(testCtx(t), "evaluate", nil, nil); !errors.Is(err, io.EOF) {
		t.Fatalf("second call: want wrapped io.EOF, got %v", err)
	}
}

func TestCallAfterCloseAndDoubleClose(t *testing.T) {
	c, _ := newPair(t)
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	err := c.Call(testCtx(t), "threads", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "connection closed") {
		t.Fatalf("want connection closed, got %v", err)
	}
	// Must not panic by closing done twice.
	_ = c.Close()
}

// writeFailConn reads from a pipe (blocking until closed) but every write fails.
type writeFailConn struct {
	pr *io.PipeReader
	pw *io.PipeWriter
}

func (w *writeFailConn) Read(p []byte) (int, error) { return w.pr.Read(p) }
func (w *writeFailConn) Write([]byte) (int, error)  { return 0, errors.New("broken pipe") }
func (w *writeFailConn) Close() error               { return w.pw.Close() }

func TestCallSendError(t *testing.T) {
	pr, pw := io.Pipe()
	c := New(&writeFailConn{pr: pr, pw: pw})
	defer c.Close()
	err := c.Call(testCtx(t), "setBreakpoints", map[string]any{"lines": []int{3}}, nil)
	if err == nil || !strings.Contains(err.Error(), "dap: send setBreakpoints: broken pipe") {
		t.Fatalf("unexpected error: %v", err)
	}
	if n := pendingLen(c); n != 0 {
		t.Fatalf("pending leaked after send failure: %d", n)
	}
}

func TestResponseForUnknownSeqIsIgnored(t *testing.T) {
	c, f := newPair(t)
	errc := make(chan error, 1)
	go func() {
		req, err := f.recv()
		if err != nil {
			errc <- err
			return
		}
		if err := f.send(&Message{Type: "response", RequestSeq: 999, Message: "stray"}); err != nil {
			errc <- err
			return
		}
		errc <- f.send(&Message{Type: "response", RequestSeq: req.Seq, Success: true})
	}()
	if err := c.Call(testCtx(t), "pause", nil, nil); err != nil {
		t.Fatalf("stray response leaked into call: %v", err)
	}
	waitErr(t, errc)
}

func TestMalformedFrameFailsClient(t *testing.T) {
	c, f := newPair(t)
	go func() { _, _ = f.conn.Write([]byte("Content-Length: zz\r\n\r\n")) }()
	_, err := c.WaitEvent(testCtx(t))
	if err == nil || !strings.Contains(err.Error(), "bad Content-Length") {
		t.Fatalf("want bad Content-Length close error, got %v", err)
	}
}

// ---------------------------------------------------------------- reverse requests

func TestReverseRequestIsRejected(t *testing.T) {
	_, f := newPair(t)
	errc := make(chan error, 1)
	respc := make(chan *Message, 1)
	go func() {
		if err := f.send(&Message{Seq: 7, Type: "request", Command: "runInTerminal"}); err != nil {
			errc <- err
			return
		}
		m, err := f.recv()
		if err != nil {
			errc <- err
			return
		}
		respc <- m
		errc <- nil
	}()
	waitErr(t, errc)
	resp := <-respc
	if resp.Type != "response" || resp.RequestSeq != 7 || resp.Command != "runInTerminal" || resp.Success {
		t.Fatalf("unexpected reverse response: %+v", resp)
	}
	if !strings.Contains(resp.Message, "not supported") || resp.Seq < 1 {
		t.Fatalf("bad reverse response: %+v", resp)
	}
}

// ---------------------------------------------------------------- events

func TestWaitEventFiltersByName(t *testing.T) {
	c, f := newPair(t)
	errc := make(chan error, 1)
	go func() {
		for _, ev := range []string{"output", "thread", "stopped", "terminated"} {
			if err := f.send(&Message{Type: "event", Event: ev}); err != nil {
				errc <- err
				return
			}
		}
		errc <- nil
	}()
	ev, err := c.WaitEvent(testCtx(t), "stopped", "exited")
	if err != nil || ev.Event != "stopped" {
		t.Fatalf("got %+v, %v; want stopped", ev, err)
	}
	ev, err = c.WaitEvent(testCtx(t)) // no filter
	if err != nil || ev.Event != "terminated" {
		t.Fatalf("got %+v, %v; want terminated", ev, err)
	}
	waitErr(t, errc)
	if left := c.DrainEvents(); len(left) != 0 {
		t.Fatalf("non-matching events should be discarded, got %d", len(left))
	}
}

func TestDrainEventsReturnsQueuedInOrder(t *testing.T) {
	c, f := newPair(t)
	if got := c.DrainEvents(); got != nil {
		t.Fatalf("expected nil on empty queue, got %v", got)
	}
	errc := make(chan error, 1)
	go func() {
		for _, ev := range []string{"initialized", "output", "process"} {
			if err := f.send(&Message{Type: "event", Event: ev}); err != nil {
				errc <- err
				return
			}
		}
		// readLoop is sequential: once this response is delivered, the
		// events above are already queued.
		req, err := f.recv()
		if err != nil {
			errc <- err
			return
		}
		errc <- f.send(&Message{Type: "response", RequestSeq: req.Seq, Success: true})
	}()
	if err := c.Call(testCtx(t), "sync", nil, nil); err != nil {
		t.Fatal(err)
	}
	waitErr(t, errc)
	var names []string
	for _, m := range c.DrainEvents() {
		names = append(names, m.Event)
	}
	if strings.Join(names, ",") != "initialized,output,process" {
		t.Fatalf("drained %v", names)
	}
	if again := c.DrainEvents(); len(again) != 0 {
		t.Fatalf("second drain should be empty, got %d", len(again))
	}
	if c.Events() == nil {
		t.Fatal("Events channel is nil")
	}
}

func TestWaitEventContextCancel(t *testing.T) {
	c, _ := newPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.WaitEvent(ctx, "stopped"); !errors.Is(err, context.Canceled) {
		t.Fatalf("want Canceled, got %v", err)
	}
}

func TestWaitEventAfterClose(t *testing.T) {
	c, _ := newPair(t)
	_ = c.Close()
	if _, err := c.WaitEvent(testCtx(t), "stopped"); err == nil || !strings.Contains(err.Error(), "connection closed") {
		t.Fatalf("want connection closed, got %v", err)
	}
}

func TestCloseWhileEventQueueFull(t *testing.T) {
	c, f := newPair(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < cap(c.events)+5; i++ { // overflow the buffer
			if err := f.send(&Message{Type: "event", Event: "output"}); err != nil {
				return
			}
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for len(c.events) < cap(c.events) {
		if time.Now().After(deadline) {
			t.Fatal("event queue never filled")
		}
		time.Sleep(time.Millisecond)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_ = f.conn.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("adapter writer did not unblock after Close")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("done not closed")
	}
}

// ---------------------------------------------------------------- transports

func TestDialLoopback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("loopback listen unavailable: %v", err)
	}
	defer ln.Close()
	errc := make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			errc <- err
			return
		}
		defer conn.Close()
		f := &fakeAdapter{conn: conn, r: bufio.NewReader(conn)}
		req, err := f.recv()
		if err != nil {
			errc <- err
			return
		}
		errc <- f.send(&Message{Type: "response", RequestSeq: req.Seq, Command: req.Command, Success: true,
			Body: json.RawMessage(`{"supportsStepBack":true}`)})
	}()
	c, err := Dial(testCtx(t), ln.Addr().String())
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer c.Close()
	var caps struct {
		SupportsStepBack bool `json:"supportsStepBack"`
	}
	if err := c.Call(testCtx(t), "initialize", map[string]string{"adapterID": "test"}, &caps); err != nil {
		t.Fatal(err)
	}
	waitErr(t, errc)
	if !caps.SupportsStepBack {
		t.Fatal("capabilities not decoded")
	}
}

func TestDialCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Dial(ctx, "127.0.0.1:1")
	if err == nil || !strings.Contains(err.Error(), "dap: dial 127.0.0.1:1") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStartStdioErrors(t *testing.T) {
	tests := []struct{ name, cmd, want string }{
		{"empty", "", "empty adapter command"},
		{"whitespace", "   \t ", "empty adapter command"},
		{"missing binary", "opentmd-definitely-missing-adapter-xyz --flag", "dap: start"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, err := StartStdio(tc.cmd)
			if err == nil {
				_ = c.Close()
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %q in %v", tc.want, err)
			}
		})
	}
}

// `cat` as adapter: it echoes our request, the client treats the echo as a
// reverse request and answers with an error response, which cat echoes back
// and which then matches the pending call (request_seq == our seq).
func TestStartStdioEchoAdapter(t *testing.T) {
	if _, err := exec.LookPath("cat"); err != nil {
		t.Skip("cat not available")
	}
	c, err := StartStdio("cat")
	if err != nil {
		t.Fatalf("StartStdio: %v", err)
	}
	err = c.Call(testCtx(t), "ping", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "dap: ping: reverse requests are not supported") {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Call(testCtx(t), "ping", nil, nil); err == nil {
		t.Fatal("expected error after Close")
	}
}

func TestFrameKeepsFailedSuccessField(t *testing.T) {
	b, err := Frame(&Message{Seq: 1, Type: "response", RequestSeq: 3, Command: "runInTerminal", Success: false})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"success":false`) {
		t.Fatalf("response must carry success:false, got %s", b)
	}
	b, err = Frame(&Message{Seq: 2, Type: "event", Event: "stopped"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "success") {
		t.Fatalf("events must not carry success, got %s", b)
	}
}

// hangupTransport answers the first request and hits EOF *inside* Write, and
// only returns once the client has observed the hang-up. Call therefore
// reaches its select with both the response and the closed connection ready.
type hangupTransport struct {
	pr       *io.PipeReader
	pw       *io.PipeWriter
	once     sync.Once
	hungUp   chan struct{}
	isClosed func() bool
}

func (h *hangupTransport) Read(p []byte) (int, error) { return h.pr.Read(p) }
func (h *hangupTransport) Close() error               { return h.pr.Close() }
func (h *hangupTransport) Write(p []byte) (int, error) {
	if !bytes.HasPrefix(p, []byte("Content-Length")) {
		h.once.Do(func() {
			b, _ := Frame(&Message{Type: "response", RequestSeq: 1, Command: "disconnect", Success: true})
			go func() {
				_, _ = h.pw.Write(b)
				_ = h.pw.Close()
			}()
			deadline := time.Now().Add(2 * time.Second)
			for !h.isClosed() && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
		})
	}
	return len(p), nil
}

// Regression: an adapter that replies and immediately hangs up (typical after
// "disconnect") made Call randomly return "connection closed" instead of the
// response, because select picked between the ready response and c.done.
func TestCallKeepsResponseWhenAdapterClosesRightAfter(t *testing.T) {
	for i := 0; i < 50; i++ {
		pr, pw := io.Pipe()
		h := &hangupTransport{pr: pr, pw: pw}
		c := New(h)
		h.isClosed = func() bool {
			select {
			case <-c.done:
				return true
			default:
				return false
			}
		}
		if err := c.Call(testCtx(t), "disconnect", nil, nil); err != nil {
			t.Fatalf("iteration %d: %v", i, err)
		}
		_ = c.Close()
	}
}
