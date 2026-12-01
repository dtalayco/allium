package driver_test

import (
	"testing"

	"github.com/dtalayco/allium/poc/internal/driver"
	"github.com/dtalayco/allium/poc/internal/model"
)

func TestNeighborRemote(t *testing.T) {
	n := driver.Neighbor{LocalInterface: "Ethernet0", RemoteDevice: "spine1", RemoteInterface: "Ethernet4"}
	want := model.InterfaceID{Device: "spine1", Name: "Ethernet4"}
	if got := n.Remote(); got != want {
		t.Errorf("Remote() = %s, want %s", got, want)
	}
}
