// Package redis is a minimal Redis client: one connection, the RESP2
// protocol, and the few read commands the SONiC Driver needs.
//
// It exists so the POC does not take a dependency for a handful of
// commands. Requests are serialized on one connection, pipelined
// within a request, and the connection is redialed after any error.
package redis

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

// ErrConnection wraps errors dialing, writing to or reading from the
// server. The server may be down or unreachable.
var ErrConnection = errors.New("redis connection failed")

// ErrClosed reports a request on a Client after Close.
var ErrClosed = errors.New("redis client closed")

// Error is an error reply from the server, such as "ERR unknown
// command". The connection is still usable after one.
type Error string

func (e Error) Error() string { return "redis: " + string(e) }

// Client is a connection to one Redis server. It is safe for
// concurrent use; requests are serialized. The zero value is not
// usable: create one with New.
type Client struct {
	addr string

	// opMu serializes requests. It guards rd and db.
	opMu sync.Mutex
	rd   *bufio.Reader
	db   int // database selected on conn, or -1 if unknown

	// mu guards conn and closed, so Close need not wait for a request
	// in progress.
	mu     sync.Mutex
	conn   net.Conn
	closed bool
}

// New returns a Client for the server at addr ("host:port"). It does
// not connect until the first request.
func New(addr string) *Client {
	return &Client{addr: addr, db: -1}
}

// Close closes the connection. A request in progress fails. Close may
// be called more than once.
func (c *Client) Close() error {
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.closed = true
	c.mu.Unlock()
	if conn != nil {
		if err := conn.Close(); err != nil {
			return fmt.Errorf("closing redis connection to %s: %w", c.addr, err)
		}
	}
	return nil
}

// Do sends cmds as one pipeline to database db and returns one reply
// per command. A reply is a string, int64, nil, Error or []any of
// those. An Error reply does not fail the request.
//
// If ctx is done before the replies arrive, Do returns an error
// wrapping ctx.Err(). Transport errors wrap ErrConnection. If the
// server refuses to select db, Do returns an error wrapping that
// Error reply, and the connection stays open.
//
// Requests are serialized, and the wait for an earlier request does
// not watch ctx: a request queued behind a stalled one waits until
// that one's deadline before failing on its own. Callers bound this
// with their deadlines, as the SONiC Driver does with its timeout.
func (c *Client) Do(ctx context.Context, db int, cmds ...[]string) ([]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("redis %s: %w", c.addr, err)
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()

	conn, err := c.connect(ctx)
	if err != nil {
		return nil, err
	}
	replies, err := c.exchange(ctx, conn, db, cmds)
	var selectErr *selectError
	switch {
	case errors.As(err, &selectErr):
		// The server answered; the connection is fine.
		return nil, fmt.Errorf("redis %s: %w", c.addr, selectErr)
	case err != nil:
		c.drop(conn)
		return nil, c.classify(ctx, err)
	}
	return replies, nil
}

// connect returns the current connection, dialing if there is none.
// The caller holds opMu.
func (c *Client) connect(ctx context.Context) (net.Conn, error) {
	c.mu.Lock()
	closed, conn := c.closed, c.conn
	c.mu.Unlock()
	if closed {
		return nil, fmt.Errorf("redis %s: %w", c.addr, ErrClosed)
	}
	if conn != nil {
		return conn, nil
	}

	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		return nil, c.classify(ctx, err)
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = conn.Close() // never used
		return nil, fmt.Errorf("redis %s: %w", c.addr, ErrClosed)
	}
	c.conn = conn
	c.mu.Unlock()
	c.rd = bufio.NewReader(conn)
	c.db = -1
	return conn, nil
}

// drop closes conn after an error, so the next request redials.
func (c *Client) drop(conn net.Conn) {
	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
	}
	c.mu.Unlock()
	_ = conn.Close() // already failed; the error says why
}

// classify wraps err from a failed dial or exchange: as ctx's error if
// ctx is done, as ErrClosed if the Client was closed, and otherwise
// as ErrConnection.
func (c *Client) classify(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("redis %s: %w", c.addr, ctxErr)
	}
	// The connection deadline is ctx's deadline, and it can fire just
	// before ctx's own timer does.
	if pastDeadline(ctx) {
		return fmt.Errorf("redis %s: %w", c.addr, context.DeadlineExceeded)
	}
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return fmt.Errorf("redis %s: %w", c.addr, ErrClosed)
	}
	return fmt.Errorf("redis %s: %w: %w", c.addr, ErrConnection, err)
}

// pastDeadline reports whether ctx has a deadline that has passed,
// even if ctx is not yet marked done.
func pastDeadline(ctx context.Context) bool {
	dl, ok := ctx.Deadline()
	return ok && !time.Now().Before(dl)
}

// exchange writes the pipeline (with a SELECT first if needed) and
// reads its replies. It honors ctx by setting the connection deadline.
func (c *Client) exchange(ctx context.Context, conn net.Conn, db int, cmds [][]string) ([]any, error) {
	deadline, _ := ctx.Deadline() // zero means none
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("setting deadline: %w", err)
	}
	// Cancellation without a deadline: unblock I/O when ctx is done.
	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Unix(1, 0)) // in the past
	})
	defer func() {
		// If the cancel func has started, it may set the deadline after
		// a later request sets its own, so the connection can't be
		// trusted. Redial instead.
		if !stop() {
			c.drop(conn)
		}
	}()

	selecting := c.db != db
	if selecting {
		cmds = append([][]string{{"SELECT", strconv.Itoa(db)}}, cmds...)
	}
	w := bufio.NewWriter(conn)
	for _, cmd := range cmds {
		writeCommand(w, cmd)
	}
	if err := w.Flush(); err != nil {
		return nil, fmt.Errorf("writing: %w", err)
	}

	replies := make([]any, len(cmds))
	for i := range cmds {
		r, err := readReply(c.rd)
		if err != nil {
			return nil, fmt.Errorf("reading reply: %w", err)
		}
		replies[i] = r
	}
	if selecting {
		if e, ok := replies[0].(Error); ok {
			return nil, &selectError{db: db, err: e}
		}
		c.db = db
		replies = replies[1:]
	}
	return replies, nil
}

// selectError reports an Error reply to SELECT. The pipeline's other
// replies are discarded, since those commands ran in the wrong
// database.
type selectError struct {
	db  int
	err Error
}

func (e *selectError) Error() string {
	return fmt.Sprintf("selecting database %d: %v", e.db, e.err)
}

func (e *selectError) Unwrap() error { return e.err }

// HGetAll returns the fields of each hash in keys, from database db,
// in one pipeline. A missing key gives an empty map.
func (c *Client) HGetAll(ctx context.Context, db int, keys ...string) ([]map[string]string, error) {
	cmds := make([][]string, len(keys))
	for i, k := range keys {
		cmds[i] = []string{"HGETALL", k}
	}
	replies, err := c.Do(ctx, db, cmds...)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]string, len(keys))
	for i, r := range replies {
		h, err := toHash(r)
		if err != nil {
			return nil, fmt.Errorf("redis %s: HGETALL %q: %w", c.addr, keys[i], err)
		}
		out[i] = h
	}
	return out, nil
}

// Scan returns the keys in database db that match the glob pattern,
// using SCAN. The order is the server's.
func (c *Client) Scan(ctx context.Context, db int, pattern string) ([]string, error) {
	var keys []string
	cursor := "0"
	for {
		replies, err := c.Do(ctx, db, []string{"SCAN", cursor, "MATCH", pattern, "COUNT", "1000"})
		if err != nil {
			return nil, err
		}
		next, page, err := toScanPage(replies[0])
		if err != nil {
			return nil, fmt.Errorf("redis %s: SCAN %q: %w", c.addr, pattern, err)
		}
		keys = append(keys, page...)
		if next == "0" {
			return keys, nil
		}
		cursor = next
	}
}

func toHash(r any) (map[string]string, error) {
	if e, ok := r.(Error); ok {
		return nil, e
	}
	a, ok := r.([]any)
	if !ok || len(a)%2 != 0 {
		return nil, fmt.Errorf("unexpected reply %T", r)
	}
	h := make(map[string]string, len(a)/2)
	for i := 0; i < len(a); i += 2 {
		k, ok1 := a[i].(string)
		v, ok2 := a[i+1].(string)
		if !ok1 || !ok2 {
			return nil, errors.New("hash field or value is not a string")
		}
		h[k] = v
	}
	return h, nil
}

func toScanPage(r any) (string, []string, error) {
	if e, ok := r.(Error); ok {
		return "", nil, e
	}
	a, ok := r.([]any)
	if !ok || len(a) != 2 {
		return "", nil, fmt.Errorf("unexpected reply %T", r)
	}
	next, ok := a[0].(string)
	if !ok {
		return "", nil, errors.New("cursor is not a string")
	}
	ks, ok := a[1].([]any)
	if !ok {
		return "", nil, errors.New("key list is not an array")
	}
	keys := make([]string, len(ks))
	for i, k := range ks {
		if keys[i], ok = k.(string); !ok {
			return "", nil, errors.New("key is not a string")
		}
	}
	return next, keys, nil
}
