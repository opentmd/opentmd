// Package dap implements a minimal Debug Adapter Protocol client: framed JSON
// over stdio or a TCP socket, request/response correlation and event delivery.
// It backs the `debug` tool (launch/attach, breakpoints, stepping, stack,
// variables, evaluate).
package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Message is a DAP protocol message (request, response or event).
type Message struct {
	Seq        int             `json:"seq"`
	Type       string          `json:"type"`
	Command    string          `json:"command,omitempty"`
	Arguments  json.RawMessage `json:"arguments,omitempty"`
	RequestSeq int             `json:"request_seq,omitempty"`
	Success    bool            `json:"success,omitempty"`
	Message    string          `json:"message,omitempty"`
	Body       json.RawMessage `json:"body,omitempty"`
	Event      string          `json:"event,omitempty"`
}

// MarshalJSON always emits "success" on responses: the DAP spec makes it
// mandatory, so a failed response must carry an explicit false.
func (m Message) MarshalJSON() ([]byte, error) {
	type plain Message
	if m.Type != "response" {
		return json.Marshal(plain(m))
	}
	return json.Marshal(struct {
		plain
		Success bool `json:"success"`
	}{plain(m), m.Success})
}

// Client speaks DAP over an arbitrary read-write connection.
type Client struct {
	rw io.ReadWriteCloser

	writeMu sync.Mutex
	seq     int

	mu      sync.Mutex
	pending map[int]chan *Message
	closed  bool
	err     error

	events chan *Message
	done   chan struct{}
}

// New wraps an existing connection.
func New(rw io.ReadWriteCloser) *Client {
	c := &Client{
		rw:      rw,
		pending: map[int]chan *Message{},
		events:  make(chan *Message, 64),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c
}

// Dial connects to an adapter listening on a TCP address.
func Dial(ctx context.Context, address string) (*Client, error) {
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, fmt.Errorf("dap: dial %s: %w", address, err)
	}
	return New(conn), nil
}

// StartStdio launches an adapter command and speaks DAP over its stdio.
func StartStdio(command string) (*Client, error) {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return nil, errors.New("dap: empty adapter command")
	}
	cmd := exec.Command(fields[0], fields[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("dap: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("dap: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("dap: start %q: %w", command, err)
	}
	return New(&procConn{Reader: stdout, Writer: stdin, cmd: cmd}), nil
}

type procConn struct {
	io.Reader
	io.Writer
	cmd *exec.Cmd
}

func (p *procConn) Close() error {
	if p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	_ = p.cmd.Wait()
	return nil
}

func (c *Client) readLoop() {
	reader := bufio.NewReader(c.rw)
	for {
		msg, err := readMessage(reader)
		if err != nil {
			c.fail(err)
			return
		}
		switch msg.Type {
		case "response":
			c.mu.Lock()
			ch, ok := c.pending[msg.RequestSeq]
			if ok {
				delete(c.pending, msg.RequestSeq)
			}
			c.mu.Unlock()
			if ok {
				ch <- msg
			}
		case "event":
			select {
			case c.events <- msg:
			case <-c.done:
				return
			}
		case "request":
			// Reverse requests (runInTerminal, startDebugging) are not
			// supported; answer with an error so the adapter can continue.
			_ = c.writeMessage(&Message{
				Seq:        c.nextSeq(),
				Type:       "response",
				RequestSeq: msg.Seq,
				Command:    msg.Command,
				Success:    false,
				Message:    "reverse requests are not supported by opentmd",
			})
		}
	}
}

func (c *Client) fail(err error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	c.err = err
	pending := c.pending
	c.pending = map[int]chan *Message{}
	c.mu.Unlock()
	close(c.done)
	for _, ch := range pending {
		close(ch)
	}
}

func (c *Client) nextSeq() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seq++
	return c.seq
}

func (c *Client) writeMessage(m *Message) error {
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))
	if _, err := io.WriteString(c.rw, header); err != nil {
		return err
	}
	_, err = c.rw.Write(payload)
	return err
}

// Call sends a request and decodes its response body into out (if non-nil).
func (c *Client) Call(ctx context.Context, command string, args any, out any) error {
	select {
	case <-c.done:
		return c.closeErr()
	default:
	}
	seq := c.nextSeq()
	m := &Message{Seq: seq, Type: "request", Command: command}
	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			return err
		}
		m.Arguments = raw
	}
	ch := make(chan *Message, 1)
	c.mu.Lock()
	if c.closed {
		err := c.err
		c.mu.Unlock()
		if err == nil {
			err = errors.New("connection closed")
		}
		return fmt.Errorf("dap: %w", err)
	}
	c.pending[seq] = ch
	c.mu.Unlock()

	if err := c.writeMessage(m); err != nil {
		c.mu.Lock()
		delete(c.pending, seq)
		c.mu.Unlock()
		return fmt.Errorf("dap: send %s: %w", command, err)
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return c.closeErr()
		}
		if !resp.Success {
			msg := resp.Message
			if msg == "" {
				msg = "request failed"
			}
			return fmt.Errorf("dap: %s: %s", command, msg)
		}
		if out != nil && len(resp.Body) > 0 {
			if err := json.Unmarshal(resp.Body, out); err != nil {
				return fmt.Errorf("dap: decode %s body: %w", command, err)
			}
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, seq)
		c.mu.Unlock()
		return ctx.Err()
	}
	// No <-c.done case: fail() closes every pending channel, and a response
	// that arrived just before the adapter hung up must not be dropped.
}

func (c *Client) closeErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return fmt.Errorf("dap: connection closed: %w", c.err)
	}
	return errors.New("dap: connection closed")
}

// Events exposes protocol events (stopped, output, terminated, ...).
func (c *Client) Events() <-chan *Message { return c.events }

// WaitEvent waits for the next event named one of names, or any event when
// names is empty. Other events are discarded.
func (c *Client) WaitEvent(ctx context.Context, names ...string) (*Message, error) {
	for {
		select {
		case ev, ok := <-c.events:
			if !ok {
				return nil, c.closeErr()
			}
			if len(names) == 0 || contains(names, ev.Event) {
				return ev, nil
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-c.done:
			return nil, c.closeErr()
		}
	}
}

// DrainEvents returns all events already queued, without blocking.
func (c *Client) DrainEvents() []*Message {
	var out []*Message
	for {
		select {
		case ev, ok := <-c.events:
			if !ok {
				return out
			}
			out = append(out, ev)
		default:
			return out
		}
	}
}

// Close terminates the connection (and the adapter process when it was
// started over stdio).
func (c *Client) Close() error {
	c.mu.Lock()
	alreadyClosed := c.closed
	c.mu.Unlock()
	err := c.rw.Close()
	if !alreadyClosed {
		c.fail(io.EOF)
	}
	return err
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func readMessage(r *bufio.Reader) (*Message, error) {
	length := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			break
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(name), "Content-Length") {
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				return nil, fmt.Errorf("dap: bad Content-Length %q", value)
			}
			length = n
		}
	}
	if length < 0 {
		return nil, errors.New("dap: message without Content-Length")
	}
	if length > 64<<20 {
		return nil, fmt.Errorf("dap: message too large (%d bytes)", length)
	}
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	var m Message
	if err := json.Unmarshal(buf, &m); err != nil {
		return nil, fmt.Errorf("dap: decode message: %w", err)
	}
	return &m, nil
}

// Frame encodes a message with its Content-Length header (used by tests and
// by adapters built on this package).
func Frame(m *Message) ([]byte, error) {
	payload, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return append([]byte(fmt.Sprintf("Content-Length: %d\r\n\r\n", len(payload))), payload...), nil
}
