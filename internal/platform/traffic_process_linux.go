//go:build linux

package platform

import (
	"bufio"
	"context"
	"errors"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// SupportsTrafficNamespaces reports whether the resolver can inspect other local network namespaces.
const SupportsTrafficNamespaces = true

func trafficSocketOwners(ctx context.Context, wanted map[flowTuple]bool) ownerTables {
	return procTrafficSocketOwners(ctx, "/proc", wanted)
}

func procTrafficSocketOwners(ctx context.Context, root string, wanted map[flowTuple]bool) ownerTables {
	inodes := make(map[string]flowTuple)
	for name, network := range procFlowTables(wanted) {
		if err := readFlowInodes(ctx, filepath.Join(root, "net", name), network, wanted, inodes); err != nil && !(strings.HasSuffix(name, "6") && errors.Is(err, os.ErrNotExist)) {
			return nil
		}
	}
	if len(inodes) == 0 {
		return nil
	}
	boot := procBootTime(root)
	if boot <= 0 {
		return nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	result := ownerTables{}
	claimed := make(map[string]bool)
	// Visit each PID once for the batch. A later PID can hold an inherited
	// descriptor for an already-found inode and invalidate its attribution.
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		var owner flowOwner
		for _, fd := range fds {
			if ctx.Err() != nil {
				return nil
			}
			target, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if err != nil {
				continue
			}
			tuple, ok := inodes[target]
			if !ok {
				continue
			}
			if owner.pid == 0 {
				owner = procFlowOwner(dir, pid, boot)
			}
			claimed[target] = true
			result[tuple] = append(result[tuple], owner)
		}
	}
	// A matching socket without a visible owner also makes the tuple ambiguous.
	for inode, tuple := range inodes {
		if !claimed[inode] {
			result[tuple] = append(result[tuple], flowOwner{})
		}
	}
	return result
}

func procBootTime(root string) int64 {
	raw, err := os.ReadFile(filepath.Join(root, "stat"))
	if err != nil {
		return 0
	}
	var boot int64
	for line := range strings.SplitSeq(string(raw), "\n") {
		if value, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err = strconv.ParseInt(value, 10, 64)
			if err != nil {
				return 0
			}
			break
		}
	}
	return boot
}

func procFlowTables(wanted map[flowTuple]bool) map[string]string {
	files := map[string]string{}
	for tuple := range wanted {
		name := tuple.network
		if tuple.local.Addr().Is6() {
			name += "6"
		}
		files[name] = tuple.network
		// Dual-stack sockets can expose IPv4 mapped addresses in the IPv6 table.
		if tuple.local.Addr().Is4() {
			files[tuple.network+"6"] = tuple.network
		}
	}
	return files
}

func readFlowInodes(ctx context.Context, path, network string, wanted map[flowTuple]bool, out map[string]flowTuple) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	complete := map[string]flowTuple{}
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cols := strings.Fields(scan.Text())
		if len(cols) < 10 || cols[9] == "0" || (network == "tcp" && cols[3] != "01") {
			continue
		}
		tuple := flowTuple{network, procFlowAddress(cols[1]), procFlowAddress(cols[2])}
		if wanted[tuple] {
			complete["socket:["+cols[9]+"]"] = tuple
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	maps.Copy(out, complete)
	return nil
}

func procFlowAddress(field string) netip.AddrPort {
	local, ok := parseProcNetLocal(field)
	if !ok {
		return netip.AddrPort{}
	}
	ip, ok := netip.AddrFromSlice(local.ip)
	if !ok {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ip.Unmap(), uint16(local.port))
}

func procFlowOwner(dir string, pid int, boot int64) flowOwner {
	raw, err := os.ReadFile(filepath.Join(dir, "stat"))
	if err != nil {
		return flowOwner{}
	}
	// comm is parenthesized and may contain spaces or closing parentheses.
	end := strings.LastIndexByte(string(raw), ')')
	if end < 0 {
		return flowOwner{}
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return flowOwner{}
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil || ticks < 0 {
		return flowOwner{}
	}
	path, err := os.Readlink(filepath.Join(dir, "exe"))
	if err != nil {
		return flowOwner{}
	}
	// Linux's amd64 and arm64 /proc ABI uses USER_HZ=100.
	return flowOwner{pid, path, time.Unix(boot+ticks/100, (ticks%100)*int64(10*time.Millisecond))}
}
