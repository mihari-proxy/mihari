//go:build darwin

package platform

import (
	"bufio"
	"context"
	"io"
	"net/netip"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

//go:cgo_import_dynamic mihari_proc_pidpath proc_pidpath "/usr/lib/libproc.dylib"
var libcTrafficProcPathAddr uintptr

func trafficSocketOwners(ctx context.Context, wanted map[flowTuple]bool) ownerTables {
	// Apple's system lsof resolves socket ownership. Select only the requested
	// protocols and local port numbers in a single invocation for the batch.
	ports := map[string]map[uint16]bool{}
	for t := range wanted {
		if ports[t.network] == nil {
			ports[t.network] = map[uint16]bool{}
		}
		ports[t.network][t.local.Port()] = true
	}
	args := []string{"-nP", "-l", "-F0pfPn"}
	for network, values := range ports {
		numbers := make([]string, 0, len(values))
		for p := range values {
			numbers = append(numbers, strconv.Itoa(int(p)))
		}
		args = append(args, "-i"+strings.ToUpper(network)+":"+strings.Join(numbers, ","))
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", args...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if err = cmd.Start(); err != nil {
		return nil
	}
	result, readErr := readDarwinFlowOwners(pipe, wanted, darwinFlowOwner)
	if readErr != nil {
		_ = pipe.Close()
	} // Release a writer if its output was malformed.
	waitErr := cmd.Wait()
	if readErr != nil || ctx.Err() != nil {
		return nil
	}
	if waitErr != nil {
		// lsof returns status 1 if a requested port disappears before inspection.
		ex, ok := waitErr.(*exec.ExitError)
		if !ok || ex.ExitCode() != 1 {
			return nil
		}
	}
	return result
}

func readDarwinFlowOwners(r io.Reader, wanted map[flowTuple]bool, ownerFor func(int) flowOwner) (ownerTables, error) {
	result := ownerTables{}
	br := bufio.NewReader(r)
	cache := map[int]flowOwner{}
	var pid int
	var network, name string
	finish := func() {
		src, dst, _ := strings.Cut(name, "->")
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
			network, name = "", ""
			if field[0] == 'p' {
				pid, _ = strconv.Atoi(field[1:])
			}
		case 'P':
			network = strings.ToLower(field[1:])
		case 'n':
			name = field[1:]
		}
	}
}

func darwinFlowOwner(pid int) flowOwner {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info.Proc.P_pid != int32(pid) {
		return flowOwner{}
	}
	buf := make([]byte, 4096) // PROC_PIDPATHINFO_MAXSIZE
	n, _, errno := darwinLibcCall6(libcTrafficProcPathAddr, uintptr(pid), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0, 0)
	runtime.KeepAlive(buf)
	if errno != 0 || n == 0 || n >= uintptr(len(buf)) {
		return flowOwner{}
	}
	return flowOwner{pid, string(buf[:n]), time.Unix(info.Proc.P_starttime.Sec, int64(info.Proc.P_starttime.Usec)*1000)}
}
