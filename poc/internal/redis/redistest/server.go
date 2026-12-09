// Package redistest provides an in-memory Redis server for tests. It
// speaks enough RESP2 for package redis: PING, SELECT, HGETALL, SCAN
// and QUIT, over hashes only.
package redistest

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// Data is the server's content: database number → key → hash.
type Data map[int]map[string]map[string]string

// LoadData reads Data from a JSON file of the form
// {"<db>": {"<key>": {"field": "value"}}}, as written by the SONiC
// Driver's testdata/record.sh.
func LoadData(path string) (Data, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("loading redis data: %w", err)
	}
	var raw map[string]map[string]map[string]string
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parsing redis data %s: %w", path, err)
	}
	d := make(Data, len(raw))
	for db, keys := range raw {
		n, err := strconv.Atoi(db)
		if err != nil {
			return nil, fmt.Errorf("parsing redis data %s: database %q is not a number", path, db)
		}
		d[n] = keys
	}
	return d, nil
}

// Server is an in-memory Redis server on a local TCP port. It is
// safe for concurrent use.
type Server struct {
	ln net.Listener

	mu      sync.Mutex
	data    Data
	conns   map[net.Conn]bool
	stall   bool
	failCmd string // command name that gets an error reply
	wg      sync.WaitGroup
}

// Start starts a Server holding data (which it copies) and returns
// it. Stop it with Close.
func Start(data Data) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("starting redis test server: %w", err)
	}
	s := &Server{ln: ln, data: Data{}, conns: map[net.Conn]bool{}}
	for db, keys := range data {
		for k, h := range keys {
			s.setHash(db, k, h)
		}
	}
	s.wg.Add(1)
	go s.accept()
	return s, nil
}

// Addr returns the server's "host:port".
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close stops the server and closes its connections.
func (s *Server) Close() {
	_ = s.ln.Close() // ends accept
	s.DropConnections()
	s.wg.Wait()
}

// DropConnections closes every client connection, as a server
// restart would. The server keeps accepting new ones.
func (s *Server) DropConnections() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for c := range s.conns {
		_ = c.Close() // the handler sees the error and exits
	}
}

// SetHash replaces the hash at key in db. An empty hash deletes it.
func (s *Server) SetHash(db int, key string, h map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setHash(db, key, h)
}

func (s *Server) setHash(db int, key string, h map[string]string) {
	if len(h) == 0 {
		delete(s.data[db], key)
		return
	}
	if s.data[db] == nil {
		s.data[db] = map[string]map[string]string{}
	}
	s.data[db][key] = maps.Clone(h)
}

// SetStall makes the server read commands but not reply, until it is
// called with false.
func (s *Server) SetStall(stall bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stall = stall
}

// FailCommand makes every use of the named command (such as "SCAN")
// get an error reply. An empty name turns this off.
func (s *Server) FailCommand(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failCmd = strings.ToUpper(name)
}

func (s *Server) accept() {
	defer s.wg.Done()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return // listener closed
		}
		s.mu.Lock()
		s.conns[c] = true
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serve(c)
	}
}

func (s *Server) serve(c net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		_ = c.Close()
	}()
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	db := 0
	for {
		cmd, err := readCommand(r)
		if err != nil {
			return
		}
		s.mu.Lock()
		stall := s.stall
		s.mu.Unlock()
		if stall {
			continue
		}
		if quit := s.handle(w, &db, cmd); quit {
			_ = w.Flush()
			return
		}
		// Reply to a pipeline once its last command is read.
		if r.Buffered() == 0 {
			if err := w.Flush(); err != nil {
				return
			}
		}
	}
}

// handle writes the reply to cmd and reports whether the client quit.
func (s *Server) handle(w *bufio.Writer, db *int, cmd []string) bool {
	if len(cmd) == 0 {
		writeError(w, "ERR empty command")
		return false
	}
	name := strings.ToUpper(cmd[0])
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == s.failCmd {
		writeError(w, "ERR injected failure")
		return false
	}
	switch {
	case name == "PING":
		_, _ = w.WriteString("+PONG\r\n")
	case name == "QUIT":
		_, _ = w.WriteString("+OK\r\n")
		return true
	case name == "SELECT" && len(cmd) == 2:
		n, err := strconv.Atoi(cmd[1])
		if err != nil || n < 0 || n > 15 {
			writeError(w, "ERR DB index is out of range")
			return false
		}
		*db = n
		_, _ = w.WriteString("+OK\r\n")
	case name == "HGETALL" && len(cmd) == 2:
		h := s.data[*db][cmd[1]]
		fields := slices.Sorted(maps.Keys(h))
		writeArrayHeader(w, 2*len(fields))
		for _, f := range fields {
			writeBulk(w, f)
			writeBulk(w, h[f])
		}
	// The write commands: the double serves the write path's unit
	// tests (the sonic driver's CONFIG_DB writes) the same way the
	// lab's Redis serves them, so a property check can run the real
	// applier. HSET answers the number of new fields, DEL and EXISTS
	// the number of keys, KEYS the sorted matches.
	case name == "HSET" && len(cmd) >= 4 && len(cmd)%2 == 0:
		h := s.data[*db][cmd[1]]
		if h == nil {
			h = map[string]string{}
			s.data[*db][cmd[1]] = h
		}
		added := 0
		for i := 2; i+1 < len(cmd); i += 2 {
			if _, ok := h[cmd[i]]; !ok {
				added++
			}
			h[cmd[i]] = cmd[i+1]
		}
		writeInteger(w, added)
	case name == "DEL" && len(cmd) >= 2:
		n := 0
		for _, k := range cmd[1:] {
			if _, ok := s.data[*db][k]; ok {
				delete(s.data[*db], k)
				n++
			}
		}
		writeInteger(w, n)
	case name == "EXISTS" && len(cmd) >= 2:
		n := 0
		for _, k := range cmd[1:] {
			if _, ok := s.data[*db][k]; ok {
				n++
			}
		}
		writeInteger(w, n)
	case name == "KEYS" && len(cmd) == 2:
		var keys []string
		for k := range s.data[*db] {
			if Match(cmd[1], k) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		writeArrayHeader(w, len(keys))
		for _, k := range keys {
			writeBulk(w, k)
		}
	case name == "HGET" && len(cmd) == 3:
		if v, ok := s.data[*db][cmd[1]][cmd[2]]; ok {
			writeBulk(w, v)
		} else {
			writeNil(w)
		}
	case name == "SCAN" && len(cmd) >= 2:
		// Returns every match in one page. Only MATCH is honored.
		pattern := "*"
		for i := 2; i+1 < len(cmd); i += 2 {
			if strings.EqualFold(cmd[i], "MATCH") {
				pattern = cmd[i+1]
			}
		}
		var keys []string
		for k := range s.data[*db] {
			if Match(pattern, k) {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		writeArrayHeader(w, 2)
		writeBulk(w, "0")
		writeArrayHeader(w, len(keys))
		for _, k := range keys {
			writeBulk(w, k)
		}
	default:
		writeError(w, fmt.Sprintf("ERR unknown command or wrong arguments for %q", cmd[0]))
	}
	return false
}

// Match reports whether key matches the Redis glob pattern. It
// supports '*', '?' and backslash escapes, not character classes.
func Match(pattern, key string) bool {
	for len(pattern) > 0 {
		switch pattern[0] {
		case '*':
			for i := len(key); i >= 0; i-- {
				if Match(pattern[1:], key[i:]) {
					return true
				}
			}
			return false
		case '?':
			if key == "" {
				return false
			}
		case '\\':
			if len(pattern) > 1 {
				pattern = pattern[1:]
			}
			fallthrough
		default:
			if key == "" || key[0] != pattern[0] {
				return false
			}
		}
		pattern, key = pattern[1:], key[1:]
	}
	return key == ""
}

func writeError(w *bufio.Writer, msg string) {
	_, _ = w.WriteString("-" + msg + "\r\n")
}

func writeArrayHeader(w *bufio.Writer, n int) {
	_, _ = fmt.Fprintf(w, "*%d\r\n", n)
}

func writeInteger(w *bufio.Writer, n int) {
	_, _ = fmt.Fprintf(w, ":%d\r\n", n)
}

func writeNil(w *bufio.Writer) {
	_, _ = w.WriteString("$-1\r\n")
}

func writeBulk(w *bufio.Writer, s string) {
	_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(s), s)
}

// readCommand reads one command sent as a RESP array of bulk strings.
func readCommand(r *bufio.Reader) ([]string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return nil, errors.New("inline commands are not supported")
	}
	n, err := strconv.Atoi(line[1:])
	if err != nil || n < 0 || n > 1024 {
		return nil, fmt.Errorf("bad array length %q", line)
	}
	cmd := make([]string, n)
	for i := range cmd {
		hdr, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		hdr = strings.TrimRight(hdr, "\r\n")
		if !strings.HasPrefix(hdr, "$") {
			return nil, fmt.Errorf("bad bulk header %q", hdr)
		}
		l, err := strconv.Atoi(hdr[1:])
		if err != nil || l < 0 || l > 1<<20 {
			return nil, fmt.Errorf("bad bulk length %q", hdr)
		}
		buf := make([]byte, l+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		cmd[i] = string(buf[:l])
	}
	return cmd, nil
}
