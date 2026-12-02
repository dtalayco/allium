package redis_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/redis"
	"github.com/dtalayco/allium/poc/internal/redis/redistest"
)

func start(t *testing.T) *redistest.Server {
	t.Helper()
	s, err := redistest.Start(redistest.Data{
		0: {
			"PORT_TABLE:Ethernet0": {"admin_status": "up", "speed": "100000"},
			"PORT_TABLE:Ethernet4": {"admin_status": "down"},
			"OTHER":                {"x": "1"},
		},
		4: {"PORT|Ethernet0": {"admin_status": "up"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func newClient(t *testing.T, addr string) *redis.Client {
	t.Helper()
	c := redis.New(addr)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestHGetAll(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())
	ctx := context.Background()

	got, err := c.HGetAll(ctx, 0, "PORT_TABLE:Ethernet0", "missing", "PORT_TABLE:Ethernet4")
	if err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{
		{"admin_status": "up", "speed": "100000"},
		{},
		{"admin_status": "down"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HGetAll = %v, want %v", got, want)
	}

	// Switching databases on the same connection.
	got, err = c.HGetAll(ctx, 4, "PORT|Ethernet0", "PORT_TABLE:Ethernet0")
	if err != nil {
		t.Fatal(err)
	}
	want = []map[string]string{{"admin_status": "up"}, {}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("HGetAll db 4 = %v, want %v", got, want)
	}
}

func TestScan(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())

	got, err := c.Scan(context.Background(), 0, "PORT_TABLE:*")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PORT_TABLE:Ethernet0", "PORT_TABLE:Ethernet4"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Scan = %v, want %v", got, want)
	}

	got, err = c.Scan(context.Background(), 4, "nothing*")
	if err != nil || len(got) != 0 {
		t.Errorf("Scan no match = %v, %v; want empty", got, err)
	}
}

func TestErrorReply(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())
	ctx := context.Background()

	s.FailCommand("SCAN")
	_, err := c.Scan(ctx, 0, "*")
	var re redis.Error
	if !errors.As(err, &re) {
		t.Fatalf("Scan with error reply: err = %v, want a redis.Error", err)
	}
	if errors.Is(err, redis.ErrConnection) {
		t.Errorf("error reply wraps ErrConnection: %v", err)
	}

	// The connection stays usable.
	if _, err := c.HGetAll(ctx, 0, "OTHER"); err != nil {
		t.Errorf("HGetAll after error reply: %v", err)
	}

	replies, err := c.Do(ctx, 0, []string{"NOPE"}, []string{"PING"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := replies[0].(redis.Error); !ok || replies[1] != "PONG" {
		t.Errorf("Do replies = %#v, want [Error, PONG]", replies)
	}

	// A refused SELECT is the server's answer, not a connection
	// failure, and the connection stays on the old database.
	if _, err := c.HGetAll(ctx, 0, "OTHER"); err != nil {
		t.Fatal(err)
	}
	s.FailCommand("SELECT")
	_, err = c.HGetAll(ctx, 4, "PORT|Ethernet0")
	if !errors.As(err, &re) || errors.Is(err, redis.ErrConnection) {
		t.Errorf("failed SELECT: err = %v, want a redis.Error and not ErrConnection", err)
	}
	s.FailCommand("")
	got, err := c.HGetAll(ctx, 0, "OTHER")
	if err != nil || got[0]["x"] != "1" {
		t.Errorf("database 0 after failed SELECT = %v, %v; want x=1", got, err)
	}
	got, err = c.HGetAll(ctx, 4, "PORT|Ethernet0")
	if err != nil || got[0]["admin_status"] != "up" {
		t.Errorf("database 4 after SELECT recovers = %v, %v", got, err)
	}
}

func TestSelectOutOfRange(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())
	_, err := c.HGetAll(context.Background(), 99, "x")
	var re redis.Error
	if !errors.As(err, &re) || errors.Is(err, redis.ErrConnection) {
		t.Errorf("SELECT 99: err = %v, want a redis.Error and not ErrConnection", err)
	}
}

func TestUnreachable(t *testing.T) {
	s := start(t)
	addr := s.Addr()
	s.Close()
	c := newClient(t, addr)
	_, err := c.HGetAll(context.Background(), 0, "x")
	if !errors.Is(err, redis.ErrConnection) {
		t.Errorf("err = %v, want ErrConnection", err)
	}
}

func TestReconnect(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())
	ctx := context.Background()
	if _, err := c.HGetAll(ctx, 4, "PORT|Ethernet0"); err != nil {
		t.Fatal(err)
	}

	s.DropConnections()
	// The first request after a drop may fail, but one soon after
	// succeeds on a new connection, which must SELECT again.
	var got []map[string]string
	var err error
	for range 3 {
		if got, err = c.HGetAll(ctx, 4, "PORT|Ethernet0"); err == nil {
			break
		}
		if !errors.Is(err, redis.ErrConnection) {
			t.Fatalf("err = %v, want ErrConnection", err)
		}
	}
	if err != nil {
		t.Fatalf("no reconnect: %v", err)
	}
	if got[0]["admin_status"] != "up" {
		t.Errorf("after reconnect got %v; database not reselected?", got)
	}
}

func TestContext(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Scan(ctx, 0, "*"); !errors.Is(err, context.Canceled) {
		t.Errorf("done ctx: err = %v, want Canceled", err)
	}

	s.SetStall(true)
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.Scan(ctx, 0, "*"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline: err = %v, want DeadlineExceeded", err)
	}

	ctx, cancel = context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err := c.Scan(ctx, 0, "*"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancel mid-request: err = %v, want Canceled", err)
	}

	s.SetStall(false)
	if _, err := c.Scan(context.Background(), 0, "*"); err != nil {
		t.Errorf("after stall: %v", err)
	}
}

func TestClose(t *testing.T) {
	s := start(t)
	c := redis.New(s.Addr())
	ctx := context.Background()
	if _, err := c.Scan(ctx, 0, "*"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := c.Scan(ctx, 0, "*"); !errors.Is(err, redis.ErrClosed) {
		t.Errorf("after Close: err = %v, want ErrClosed", err)
	}

	// Close during a stalled request ends it promptly.
	c = redis.New(s.Addr())
	s.SetStall(true)
	errc := make(chan error, 1)
	go func() {
		_, err := c.Scan(ctx, 0, "*")
		errc <- err
	}()
	time.Sleep(50 * time.Millisecond)
	_ = c.Close()
	select {
	case err := <-errc:
		if !errors.Is(err, redis.ErrClosed) {
			t.Errorf("request during Close: err = %v, want ErrClosed", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not end a stalled request")
	}
}

func TestConcurrent(t *testing.T) {
	s := start(t)
	c := newClient(t, s.Addr())
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			db := 0
			if i%2 == 1 {
				db = 4
			}
			for range 20 {
				if _, err := c.HGetAll(context.Background(), db, "x"); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()
}

// serveOnce accepts one connection, reads one line-oriented request
// and writes reply, for testing malformed replies.
func serveOnce(t *testing.T, reply string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r := bufio.NewReader(conn)
		// SELECT is 3 lines of header plus args; skip what arrives.
		_ = conn.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		for {
			if _, err := r.ReadString('\n'); err != nil {
				break
			}
		}
		_, _ = conn.Write([]byte(reply))
	}()
	return ln.Addr().String()
}

func TestMalformedReplies(t *testing.T) {
	cases := map[string]string{
		"bad type":        "?x\r\n",
		"no CR":           "+OK\n",
		"bad integer":     ":x\r\n",
		"bad bulk length": "$x\r\n",
		"bulk too long":   "$999999999999\r\n",
		"bulk no CRLF":    "$2\r\nabcd",
		"negative length": "*-5\r\n",
		"truncated":       "*2\r\n$1\r\na\r\n",
		"too deep":        strings.Repeat("*1\r\n", 20),
		"empty line":      "\r\n",
		"hash odd length": "*1\r\n$1\r\na\r\n",
		"hash non-string": "*2\r\n:1\r\n:2\r\n",
		"hash wrong type": ":1\r\n",
		"line too long":   "-" + strings.Repeat("x", 5000) + "\r\n",
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			addr := serveOnce(t, "+OK\r\n"+reply) // +OK answers SELECT
			c := newClient(t, addr)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if _, err := c.HGetAll(ctx, 1, "k"); err == nil {
				t.Errorf("reply %q: no error", reply)
			}
		})
	}
}

func TestMalformedScan(t *testing.T) {
	for _, reply := range []string{
		":1\r\n",
		"*1\r\n$1\r\n0\r\n",
		"*2\r\n:0\r\n*0\r\n",
		"*2\r\n$1\r\n0\r\n:0\r\n",
		"*2\r\n$1\r\n0\r\n*1\r\n:0\r\n",
		"-ERR nope\r\n",
	} {
		addr := serveOnce(t, "+OK\r\n"+reply)
		c := newClient(t, addr)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if _, err := c.Scan(ctx, 1, "*"); err == nil {
			t.Errorf("SCAN reply %q: no error", reply)
		}
		cancel()
	}
}

func TestNullAndIntegerReplies(t *testing.T) {
	addr := serveOnce(t, "+OK\r\n$-1\r\n*-1\r\n:42\r\n")
	c := newClient(t, addr)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	got, err := c.Do(ctx, 1, []string{"GET", "a"}, []string{"X"}, []string{"Y"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []any{nil, nil, int64(42)}; !reflect.DeepEqual(got, want) {
		t.Errorf("Do = %#v, want %#v", got, want)
	}
}
