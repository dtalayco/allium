package redistest_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dtalayco/allium/poc/internal/redis/redistest"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, key string
		want         bool
	}{
		{"*", "", true},
		{"*", "abc", true},
		{"PORT|*", "PORT|Ethernet0", true},
		{"PORT|*", "PORT_TABLE:Ethernet0", false},
		{"PORT_TABLE:*", "PORT_TABLE:PortInitDone", true},
		{"a?c", "abc", true},
		{"a?c", "ac", false},
		{"a*c", "abbbc", true},
		{"a*c", "abbb", false},
		{`a\*`, "a*", true},
		{`a\*`, "ab", false},
		{"abc", "abcd", false},
	}
	for _, c := range cases {
		if got := redistest.Match(c.pattern, c.key); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.key, got, c.want)
		}
	}
}

func TestLoadData(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	d, err := redistest.LoadData(write("ok.json", `{"4": {"PORT|Ethernet0": {"speed": "100000"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if d[4]["PORT|Ethernet0"]["speed"] != "100000" {
		t.Errorf("LoadData = %v", d)
	}

	for name, s := range map[string]string{
		"notjson.json": `{`,
		"baddb.json":   `{"x": {}}`,
	} {
		if _, err := redistest.LoadData(write(name, s)); err == nil {
			t.Errorf("LoadData(%s): no error", name)
		}
	}
	if _, err := redistest.LoadData(filepath.Join(dir, "missing.json")); err == nil {
		t.Error("LoadData(missing): no error")
	}
}
