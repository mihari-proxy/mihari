//go:build windows

package platform

import (
	"context"
	"encoding/binary"
	"net/netip"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetExtendedUDPTable = modiphlpapi.NewProc("GetExtendedUdpTable")

func trafficExecutableEqual(a, b string) bool { return strings.EqualFold(a, b) }

type windowsFlowTable struct {
	network string
	v6      bool
}

func windowsFlowTables(wanted map[flowTuple]bool) map[windowsFlowTable]bool {
	tables := map[windowsFlowTable]bool{}
	for tuple := range wanted {
		tables[windowsFlowTable{tuple.network, true}] = true
		if tuple.local.Addr().Is4() {
			tables[windowsFlowTable{tuple.network, false}] = true
		}
	}
	return tables
}

func trafficSocketOwners(ctx context.Context, wanted map[flowTuple]bool) ownerTables {
	tables := windowsFlowTables(wanted)
	var pathBuffer []uint16
	result := ownerTables{}
	cache := map[uint32]flowOwner{}
	for t := range tables {
		buf, err := flowTable(t.network, t.v6)
		if err != nil || len(buf) < 4 {
			continue
		}
		size := 12
		if t.v6 {
			size = 28
		}
		if t.network == "tcp" {
			size = mibTCPRowOwnerPIDSize
			if t.v6 {
				size = mibTCP6RowOwnerPIDSize
			}
		}
		n := binary.LittleEndian.Uint32(buf[:4])
		buf = buf[4:]
		for i := uint32(0); i < n && len(buf) >= size; i++ {
			if ctx.Err() != nil {
				return nil
			}
			tuple, pid := winFlowTuple(t.network, t.v6, buf[:size])
			buf = buf[size:]
			if !wanted[tuple] {
				continue
			}
			owner, ok := cache[pid]
			if !ok {
				if pathBuffer == nil {
					pathBuffer = make([]uint16, 32768)
				}
				owner = winFlowOwner(pid, pathBuffer)
				cache[pid] = owner
			}
			result[tuple] = append(result[tuple], owner)
		}
	}
	return result
}

func flowTable(network string, v6 bool) ([]byte, error) {
	family := uint32(windows.AF_INET)
	if v6 {
		family = windows.AF_INET6
	}
	proc, class := procGetExtendedTcpTable, uint32(4) // TCP_TABLE_OWNER_PID_CONNECTIONS
	if network == "udp" {
		proc, class = procGetExtendedUDPTable, 1 // UDP_TABLE_OWNER_PID
	}
	if err := proc.Find(); err != nil {
		return nil, err
	}
	var size uint32
	var buffer []byte
	for range 4 {
		var ptr *byte
		if len(buffer) > 0 {
			ptr = &buffer[0]
		}
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&size)), 0, uintptr(family), uintptr(class), 0)
		switch windows.Errno(r) {
		case windows.ERROR_SUCCESS:
			return buffer, nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			if size == 0 {
				return nil, nil
			}
			buffer = make([]byte, size)
		default:
			return nil, windows.Errno(r)
		}
	}
	return nil, windows.ERROR_INSUFFICIENT_BUFFER
}

func winFlowTuple(network string, v6 bool, row []byte) (flowTuple, uint32) {
	tuple := flowTuple{network: network}
	address := func(data []byte, port []byte) netip.AddrPort {
		ip, _ := netip.AddrFromSlice(data)
		return netip.AddrPortFrom(ip.Unmap(), binary.BigEndian.Uint16(port))
	}
	if v6 {
		tuple.local = address(row[:16], row[20:22])
		if network == "tcp" {
			tuple.peer = address(row[24:40], row[44:46])
		}
	} else if network == "tcp" {
		tuple.local = address(row[4:8], row[8:10])
		tuple.peer = address(row[12:16], row[16:18])
	} else {
		tuple.local = address(row[:4], row[4:6])
	}
	return tuple, binary.LittleEndian.Uint32(row[len(row)-4:])
}

func winFlowOwner(pid uint32, buf []uint16) flowOwner {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return flowOwner{}
	}
	defer windows.CloseHandle(h)
	var born, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &born, &exited, &kernel, &user); err != nil {
		return flowOwner{}
	}
	n := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &n); err != nil {
		return flowOwner{}
	}
	return flowOwner{int(pid), windows.UTF16ToString(buf[:n]), time.Unix(0, born.Nanoseconds())}
}
