package platform

import (
	"encoding/binary"
	"net/netip"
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

func TestWindowsFlowTableFamilies(t *testing.T) {
	for _, tc := range []struct {
		src    string
		wantV4 bool
	}{{"192.0.2.4:4000", true}, {"[2001:db8::4]:4000", false}} {
		tables := windowsFlowTables(map[flowTuple]bool{{network: "tcp", local: netip.MustParseAddrPort(tc.src)}: true})
		if tables[windowsFlowTable{"tcp", false}] != tc.wantV4 || !tables[windowsFlowTable{"tcp", true}] {
			t.Fatalf("socket tables for %s: %v", tc.src, tables)
		}
	}
}

func TestWindowsFlowTuple_RowLayouts(t *testing.T) {
	for _, tc := range []struct {
		network                 string
		v6                      bool
		rowSize, portAt, peerAt int
		localIP, remoteIP       string
	}{
		{"udp", false, 12, 4, 0, "127.0.0.1", ""}, {"udp", true, 28, 20, 0, "2001:db8::4", ""},
		{"tcp", true, 56, 20, 44, "2001:db8::4", "2001:db8::7"}, {"tcp", true, 56, 20, 44, "::ffff:192.0.2.4", "::ffff:192.0.2.7"},
	} {
		row := make([]byte, tc.rowSize)
		local := netip.MustParseAddr(tc.localIP)
		copy(row, local.AsSlice())
		binary.BigEndian.PutUint16(row[tc.portAt:], 50123)
		var wantRemote netip.AddrPort
		if tc.peerAt != 0 {
			peer := netip.MustParseAddr(tc.remoteIP)
			copy(row[24:40], peer.AsSlice())
			binary.BigEndian.PutUint16(row[tc.peerAt:], 443)
			wantRemote = netip.AddrPortFrom(peer.Unmap(), 443)
		}
		binary.LittleEndian.PutUint32(row[len(row)-4:], 515)
		flow, pid := winFlowTuple(tc.network, tc.v6, row)
		if flow.local != netip.AddrPortFrom(local.Unmap(), 50123) || flow.peer != wantRemote || flow.network != tc.network || pid != 515 {
			t.Fatalf("row %+v => %+v, pid %d", tc, flow, pid)
		}
	}
}

func TestWindowsTrafficExecutableCase(t *testing.T) {
	if !trafficExecutableEqual("C:\\Applications\\APP.EXE", "c:\\Applications\\app.exe") || !trafficExecutableEqual("APP.EXE", "app.exe") {
		t.Fatal("case-only spelling rejected")
	}
}
