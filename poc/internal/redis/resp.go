package redis

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
)

// Limits on reply sizes, so a bad server cannot make the client
// allocate without bound. SONiC replies are far smaller.
const (
	maxBulkLen  = 64 << 20
	maxArrayLen = 1 << 20
	maxDepth    = 8
)

// writeCommand writes cmd as a RESP array of bulk strings. A
// bufio.Writer keeps its first error, so errors surface when w is
// flushed.
func writeCommand(w *bufio.Writer, cmd []string) {
	_, _ = fmt.Fprintf(w, "*%d\r\n", len(cmd))
	for _, arg := range cmd {
		_, _ = fmt.Fprintf(w, "$%d\r\n%s\r\n", len(arg), arg)
	}
}

// readReply reads one RESP2 reply: a string (simple or bulk), int64,
// nil (null bulk or array), Error, or []any.
func readReply(r *bufio.Reader) (any, error) {
	return readValue(r, 0)
}

func readValue(r *bufio.Reader, depth int) (any, error) {
	line, err := readLine(r)
	if err != nil {
		return nil, err
	}
	if line == "" {
		return nil, errors.New("empty reply line")
	}
	body := line[1:]
	switch line[0] {
	case '+':
		return body, nil
	case '-':
		return Error(body), nil
	case ':':
		n, err := strconv.ParseInt(body, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("bad integer reply %q", body)
		}
		return n, nil
	case '$':
		n, err := parseLen(body, maxBulkLen)
		if err != nil || n < 0 {
			return nil, err
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, fmt.Errorf("reading bulk string: %w", err)
		}
		if buf[n] != '\r' || buf[n+1] != '\n' {
			return nil, errors.New("bulk string not terminated by CRLF")
		}
		return string(buf[:n]), nil
	case '*':
		if depth >= maxDepth {
			return nil, errors.New("reply nested too deeply")
		}
		n, err := parseLen(body, maxArrayLen)
		if err != nil || n < 0 {
			return nil, err
		}
		a := make([]any, n)
		for i := range a {
			if a[i], err = readValue(r, depth+1); err != nil {
				return nil, err
			}
		}
		return a, nil
	default:
		return nil, fmt.Errorf("unknown reply type %q", line[0])
	}
}

// parseLen parses a bulk or array length. It returns -1, nil for a
// null value.
func parseLen(s string, limit int) (int, error) {
	n, err := strconv.Atoi(s)
	switch {
	case err != nil:
		return 0, fmt.Errorf("bad length %q", s)
	case n == -1:
		return -1, nil
	case n < -1 || n > limit:
		return 0, fmt.Errorf("length %d out of range", n)
	}
	return n, nil
}

// readLine reads a CRLF-terminated line and returns it without the
// CRLF. A line must fit in r's buffer (4096 bytes by default); that
// bounds simple string and error replies as the limits above bound
// the rest.
func readLine(r *bufio.Reader) (string, error) {
	b, err := r.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		return "", errors.New("reply line too long")
	}
	if err != nil {
		return "", err
	}
	line := string(b)
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return "", errors.New("reply line not terminated by CRLF")
	}
	return line[:len(line)-2], nil
}
