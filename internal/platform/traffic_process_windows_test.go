package platform

import (
	"encoding/binary"
	"testing"
)

func TestWindowsTrafficTuple_DistinguishesPeerAndOwner(t *testing.T) {
	row := make([]byte, 24)
	copy(row[4:8], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(row[8:], 50123)
	copy(row[12:16], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(row[16:], 7890)
	binary.LittleEndian.PutUint32(row[20:], 312)
	got, pid := winFlowTuple("tcp", false, row)
	if pid != 312 || got.local.String() != "127.0.0.1:50123" || got.peer.String() != "127.0.0.1:7890" {
		t.Fatalf("%+v pid %d", got, pid)
	}
}
