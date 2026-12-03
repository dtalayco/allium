// Package labtest helps integration tests that run against a live
// sonic-lab. lab/lab-test.sh (make lab-test) runs them in a container
// on the lab network and sets:
//
//   - ALLIUM_LAB_SWITCHES: "leaf1=172.18.0.8:6380 leaf2=..."
//   - ALLIUM_LAB_TOPOLOGY: path to the lab's topology.yml
//   - ALLIUM_LAB_WEBMESH: the webmesh API's base URL
//   - ALLIUM_LAB_TRAFFIC: "<from> <to>", two hosts between which
//     lab-test.sh keeps pings flowing while the tests run
//
// Without them, the helpers skip the test, so lab tests are skipped
// by go test ./....
package labtest

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/intent"
	"github.com/dtalayco/allium/poc/internal/model"
)

// Switches returns a SONiC Driver Config for each lab switch, or skips
// t.
func Switches(t *testing.T) []sonic.Config {
	t.Helper()
	spec := os.Getenv("ALLIUM_LAB_SWITCHES")
	if spec == "" {
		t.Skip("ALLIUM_LAB_SWITCHES not set; run 'make lab-test' with the lab up")
	}
	var cfgs []sonic.Config
	for _, entry := range strings.Fields(spec) {
		name, addr, ok := strings.Cut(entry, "=")
		if !ok {
			t.Fatalf("bad ALLIUM_LAB_SWITCHES entry %q", entry)
		}
		cfgs = append(cfgs, sonic.Config{Device: model.DeviceID(name), Addr: addr})
	}
	return cfgs
}

// Lab returns the lab's topology.yml as Intended State, or skips t.
func Lab(t *testing.T) *intent.SonicLab {
	t.Helper()
	path := os.Getenv("ALLIUM_LAB_TOPOLOGY")
	if path == "" {
		t.Skip("ALLIUM_LAB_TOPOLOGY not set; run 'make lab-test' with the lab up")
	}
	lab, err := intent.LoadSonicLab(path)
	if err != nil {
		t.Fatal(err)
	}
	return lab
}

// SwitchLinks returns the lab's switch-to-switch Links, sorted, or
// skips t. Host Links are left out, because hosts do not run LLDP.
func SwitchLinks(t *testing.T) []model.Link {
	t.Helper()
	lab := Lab(t)
	var links []model.Link
	for _, l := range lab.Topology.Links() {
		if slices.Contains(lab.Switches, l.A().Device) && slices.Contains(lab.Switches, l.B().Device) {
			links = append(links, l)
		}
	}
	return links
}

// Traffic returns the hosts lab-test.sh sends traffic between while
// the tests run, or skips t. lab-test.sh sends 1400-byte pings every
// 10 ms, from one host to the other and back. In the lab that
// measured about 80 KB/s each way; background traffic, such as LLDP
// and BGP, is under 1 KB/s.
func Traffic(t *testing.T) (from, to model.DeviceID) {
	t.Helper()
	spec := os.Getenv("ALLIUM_LAB_TRAFFIC")
	if spec == "" {
		t.Skip("ALLIUM_LAB_TRAFFIC not set; run 'make lab-test' with the lab up")
	}
	f := strings.Fields(spec)
	if len(f) != 2 {
		t.Fatalf("bad ALLIUM_LAB_TRAFFIC %q, want \"<from> <to>\"", spec)
	}
	return model.DeviceID(f[0]), model.DeviceID(f[1])
}

// webmeshClient bounds each webmesh request, so a hung webmesh fails
// the test instead of hanging it.
var webmeshClient = &http.Client{Timeout: 10 * time.Second}

// SetLinkUp brings a lab Link up or down through the webmesh API at
// ALLIUM_LAB_WEBMESH, or skips t if that is not set.
//
// Webmesh names a Link "<a>-linux:<port><-><b>-linux:<port>", with the
// ends in topology.yml order, so both orders are tried.
func SetLinkUp(t *testing.T, l model.Link, up bool) {
	t.Helper()
	base := os.Getenv("ALLIUM_LAB_WEBMESH")
	if base == "" {
		t.Skip("ALLIUM_LAB_WEBMESH not set; run 'make lab-test' with the lab up")
	}
	state := "down"
	if up {
		state = "up"
	}
	name := func(i model.InterfaceID) string { return fmt.Sprintf("%s-linux:%s", i.Device, i.Name) }
	var last string
	for _, id := range []string{name(l.A()) + "<->" + name(l.B()), name(l.B()) + "<->" + name(l.A())} {
		u := fmt.Sprintf("%s/v1/links/%s/%s", base, url.PathEscape(id), state)
		resp, err := webmeshClient.Post(u, "", nil)
		if err != nil {
			t.Fatalf("webmesh: %v", err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return
		}
		last = fmt.Sprintf("%s: %s %s", u, resp.Status, body)
	}
	t.Fatalf("webmesh did not set %s %s: %s", l, state, last)
}
