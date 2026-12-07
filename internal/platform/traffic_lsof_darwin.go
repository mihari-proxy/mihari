//go:build darwin

package platform

import (
	"bufio"
	"io"
	"net/netip"
	"strconv"
	"strings"
)

func readDarwinFlowOwners(r io.Reader, wanted map[flowTuple]bool, ownerFor func(int) flowOwner) (ownerTables, error) {
	result := ownerTables{}
	br := bufio.NewReader(r)
	cache := map[int]flowOwner{}
	var pid int
	var network, name, family string
	finish := func() {
		src, dst, _ := strings.Cut(name, "->")
		if port, ok := strings.CutPrefix(src, "*:"); ok {
			switch family {
			case "IPv4":
				src = "0.0.0.0:" + port
			case "IPv6":
				src = "[::]:" + port
			default:
				return // File type is needed to interpret lsof's wildcard.
			}
		}
		local, err := netip.ParseAddrPort(src)
		if err != nil {
			return
		}
		peer := netip.AddrPort{}
		if dst != "" {
			peer, err = netip.ParseAddrPort(dst)
			if err != nil {
				return
			}
			peer = netip.AddrPortFrom(peer.Addr().Unmap(), peer.Port())
		}
		tuple := flowTuple{network, netip.AddrPortFrom(local.Addr().Unmap(), local.Port()), peer}
		if !wanted[tuple] {
			return
		}
		owner, ok := cache[pid]
		if !ok {
			owner = ownerFor(pid)
			cache[pid] = owner
		}
		result[tuple] = append(result[tuple], owner)
	}
	for {
		field, err := br.ReadString(0)
		if err == io.EOF {
			finish()
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		field = strings.TrimLeft(strings.TrimSuffix(field, "\x00"), "\n")
		if field == "" {
			continue
		}
		switch field[0] {
		case 'p', 'f':
			finish()
			network, name, family = "", "", ""
			if field[0] == 'p' {
				pid, _ = strconv.Atoi(field[1:])
			}
		case 't':
			family = field[1:]
		case 'P':
			network = strings.ToLower(field[1:])
		case 'n':
			name = field[1:]
		}
	}
}
