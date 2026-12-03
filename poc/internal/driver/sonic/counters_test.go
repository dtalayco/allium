package sonic_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/dtalayco/allium/poc/internal/driver/sonic"
	"github.com/dtalayco/allium/poc/internal/model"
	"github.com/dtalayco/allium/poc/internal/redis/redistest"
)

// leaf1Stat returns a statistic for a port from the recorded leaf1
// data.
func leaf1Stat(t *testing.T, data redistest.Data, port, stat string) uint64 {
	t.Helper()
	oid := data[2]["COUNTERS_PORT_NAME_MAP"][port]
	v, err := strconv.ParseUint(data[2]["COUNTERS:"+oid][stat], 10, 64)
	if err != nil {
		t.Fatalf("recorded %s %s: %v", port, stat, err)
	}
	return v
}

func TestCountersRecorded(t *testing.T) {
	data, err := redistest.LoadData(leaf1)
	if err != nil {
		t.Fatal(err)
	}
	s := startLeaf1(t)
	d := newDriver(t, sonic.Config{Addr: s.Addr()})

	before := time.Now()
	cs, err := d.Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 32 {
		t.Fatalf("got counters for %d ports, want 32", len(cs))
	}
	// Ethernet8 is host1's port, which carried pings when the data was
	// recorded.
	stat := func(name string) uint64 { return leaf1Stat(t, data, "Ethernet8", "SAI_PORT_STAT_IF_"+name) }
	want := model.Counters{
		InOctets:    stat("IN_OCTETS"),
		OutOctets:   stat("OUT_OCTETS"),
		InPackets:   stat("IN_UCAST_PKTS") + stat("IN_NON_UCAST_PKTS"),
		OutPackets:  stat("OUT_UCAST_PKTS") + stat("OUT_NON_UCAST_PKTS"),
		InErrors:    stat("IN_ERRORS"),
		OutErrors:   stat("OUT_ERRORS"),
		InDiscards:  stat("IN_DISCARDS"),
		OutDiscards: stat("OUT_DISCARDS"),
	}
	got := cs["Ethernet8"]
	if got.Time.Before(before) || got.Time.After(time.Now()) {
		t.Errorf("Time = %v, want the time of the read", got.Time)
	}
	got.Time = time.Time{}
	if got != want {
		t.Errorf("Ethernet8 = %+v, want %+v", got, want)
	}
	if got.InOctets < 100_000 || got.OutOctets < 100_000 {
		t.Errorf("Ethernet8 = %+v, want the recorded ping traffic (over 100 KB each way)", got)
	}
}

// counterServer serves a name map and the given COUNTERS hashes.
func counterServer(t *testing.T, names map[string]string, stats map[string]map[string]string) *redistest.Server {
	t.Helper()
	keys := map[string]map[string]string{"COUNTERS_PORT_NAME_MAP": names}
	for oid, h := range stats {
		keys["COUNTERS:"+oid] = h
	}
	s, err := redistest.Start(redistest.Data{2: keys})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestCountersFields(t *testing.T) {
	s := counterServer(t,
		map[string]string{"Ethernet0": "oid:1", "Ethernet4": "oid:2", "Ethernet8": "oid:3"},
		map[string]map[string]string{
			"oid:1": {
				"SAI_PORT_STAT_IF_IN_OCTETS":          "1000",
				"SAI_PORT_STAT_IF_OUT_OCTETS":         "2000",
				"SAI_PORT_STAT_IF_IN_UCAST_PKTS":      "10",
				"SAI_PORT_STAT_IF_IN_NON_UCAST_PKTS":  "3",
				"SAI_PORT_STAT_IF_OUT_UCAST_PKTS":     "20",
				"SAI_PORT_STAT_IF_OUT_NON_UCAST_PKTS": "4",
				"SAI_PORT_STAT_IF_IN_ERRORS":          "5",
				"SAI_PORT_STAT_IF_OUT_ERRORS":         "6",
				"SAI_PORT_STAT_IF_IN_DISCARDS":        "7",
				"SAI_PORT_STAT_IF_OUT_DISCARDS":       "8",
			},
			// Garbage and missing fields read as zero.
			"oid:2": {
				"SAI_PORT_STAT_IF_IN_OCTETS":  "18446744073709551615", // max uint64
				"SAI_PORT_STAT_IF_OUT_OCTETS": "-1",
				"SAI_PORT_STAT_IF_IN_ERRORS":  "x",
			},
			// Ethernet8 (oid:3) has no statistics yet.
		})
	d := newDriver(t, sonic.Config{Addr: s.Addr()})
	cs, err := d.Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("Counters = %+v, want Ethernet0 and Ethernet4 only", cs)
	}
	e0 := cs["Ethernet0"]
	e0.Time = time.Time{}
	want := model.Counters{
		InOctets: 1000, OutOctets: 2000, InPackets: 13, OutPackets: 24,
		InErrors: 5, OutErrors: 6, InDiscards: 7, OutDiscards: 8,
	}
	if e0 != want {
		t.Errorf("Ethernet0 = %+v, want %+v", e0, want)
	}
	e4 := cs["Ethernet4"]
	e4.Time = time.Time{}
	if e4 != (model.Counters{InOctets: 1<<64 - 1}) {
		t.Errorf("Ethernet4 = %+v, want only InOctets set", e4)
	}
	if cs["Ethernet0"].Time != cs["Ethernet4"].Time {
		t.Error("samples from one call have different Times")
	}
}

func TestCountersNoNameMap(t *testing.T) {
	s := counterServer(t, nil, nil)
	d := newDriver(t, sonic.Config{Addr: s.Addr()})
	if cs, err := d.Counters(context.Background()); err == nil {
		t.Errorf("Counters = %v, want an error for a missing name map", cs)
	}
}

func TestCountersCustomDB(t *testing.T) {
	s, err := redistest.Start(redistest.Data{7: {
		"COUNTERS_PORT_NAME_MAP": {"Ethernet0": "oid:1"},
		"COUNTERS:oid:1":         {"SAI_PORT_STAT_IF_IN_OCTETS": "42"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	d := newDriver(t, sonic.Config{Addr: s.Addr(), DBs: sonic.DBs{Counters: 7, Config: 4}})
	cs, err := d.Counters(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if cs["Ethernet0"].InOctets != 42 {
		t.Errorf("Counters = %+v, want Ethernet0 in_octets 42 from database 7", cs)
	}
}
