package api

import "testing"

// A client that does not take events gets only the latest of each
// kind, in the order they were published, and is told how many were
// coalesced. Publishing never waits for it.
func TestHubCoalesces(t *testing.T) {
	h := newHub()
	h.publish(kindTopology, []byte("t1"))
	c := h.subscribe()
	if evs, n := c.take(); len(evs) != 1 || string(evs[0].data) != "t1" || n != 0 {
		t.Fatalf("on subscribe: %d events, %d coalesced; want the latest topology", len(evs), n)
	}
	for range 100 {
		h.publish(kindRates, []byte("r"))
	}
	h.publish(kindTopology, []byte("t2"))
	h.publish(kindRates, []byte("r-last"))
	select {
	case <-c.wake:
	default:
		t.Fatal("client not woken")
	}
	evs, n := c.take()
	if len(evs) != 2 || string(evs[0].data) != "t2" || string(evs[1].data) != "r-last" || evs[0].id > evs[1].id {
		t.Errorf("got %d events, want t2 then r-last", len(evs))
	}
	if n != 100 {
		t.Errorf("coalesced %d, want 100", n)
	}
	if evs, _ := c.take(); len(evs) != 0 {
		t.Errorf("second take: %d events, want none", len(evs))
	}
	h.unsubscribe(c)
	if h.count() != 0 {
		t.Errorf("count = %d after unsubscribe", h.count())
	}
	h.close()
	h.close() // twice is fine
	<-h.done
}
