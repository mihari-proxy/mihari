package platform

import (
	"bytes"
	"context"
	"encoding/binary"
	"net/netip"

	"golang.org/x/sys/unix"
)

// Linux uapi/linux/netfilter/nfnetlink_conntrack.h. Attribute numbers are
// scoped to their enclosing nest (entry, tuple, IP or protocol).
const (
	ctNew        = unix.NFNL_SUBSYS_CTNETLINK << 8
	ctGet        = ctNew | 1
	ctOriginal   = 1
	ctReply      = 2
	ctTupleIP    = 1
	ctTupleProto = 2
)

func ctAttr(kind uint16, data []byte) []byte {
	n := 4 + len(data)
	out := make([]byte, (n+3)&^3)
	binary.NativeEndian.PutUint16(out, uint16(n))
	binary.NativeEndian.PutUint16(out[2:], kind)
	copy(out[4:], data)
	return out
}

func ctTuple(t flowTuple) []byte {
	src, dst := t.local, t.peer
	srcAttr := uint16(1)
	if src.Addr().Is6() {
		srcAttr = 3
	}
	ip := append(ctAttr(srcAttr, src.Addr().AsSlice()), ctAttr(srcAttr+1, dst.Addr().AsSlice())...)
	protocol := byte(unix.IPPROTO_TCP)
	if t.network == "udp" {
		protocol = unix.IPPROTO_UDP
	}
	proto := ctAttr(1, []byte{protocol})
	proto = append(proto, ctAttr(2, binary.BigEndian.AppendUint16(nil, src.Port()))...)
	proto = append(proto, ctAttr(3, binary.BigEndian.AppendUint16(nil, dst.Port()))...)
	return append(ctAttr(ctTupleIP|unix.NLA_F_NESTED, ip), ctAttr(ctTupleProto|unix.NLA_F_NESTED, proto)...)
}

func reverseTuple(t flowTuple) flowTuple { return flowTuple{t.network, t.peer, t.local} }

// A fresh socket and sequence number identify one exact reply-direction GET in
// the default zone. No dump, subscription, DNS lookup or table mutation.
func conntrackOriginal(ctx context.Context, observed flowTuple) (flowTuple, bool) {
	if ctx.Err() != nil || !observed.local.IsValid() || !observed.peer.IsValid() || observed.local.Addr().BitLen() != observed.peer.Addr().BitLen() || (observed.network != "tcp" && observed.network != "udp") {
		return flowTuple{}, false
	}
	fd, err := unix.Socket(unix.AF_NETLINK, unix.SOCK_RAW|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.NETLINK_NETFILTER)
	if err != nil {
		return flowTuple{}, false
	}
	defer func() { _ = unix.Close(fd) }()
	msg := make([]byte, unix.NLMSG_HDRLEN+4)
	msg[unix.NLMSG_HDRLEN] = unix.AF_INET
	if observed.local.Addr().Is6() {
		msg[unix.NLMSG_HDRLEN] = unix.AF_INET6
	}
	msg = append(msg, ctAttr(ctReply|unix.NLA_F_NESTED, ctTuple(reverseTuple(observed)))...)
	binary.NativeEndian.PutUint32(msg, uint32(len(msg)))
	binary.NativeEndian.PutUint16(msg[4:], ctGet)
	binary.NativeEndian.PutUint16(msg[6:], unix.NLM_F_REQUEST)
	binary.NativeEndian.PutUint32(msg[8:], 1)
	if err := unix.Sendto(fd, msg, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return flowTuple{}, false
	}
	n, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}, 20)
	if n != 1 || err != nil || ctx.Err() != nil {
		return flowTuple{}, false
	}
	var buf [8192]byte
	n, from, err := unix.Recvfrom(fd, buf[:], unix.MSG_TRUNC)
	kernel, ok := from.(*unix.SockaddrNetlink)
	if err != nil || !ok || kernel.Pid != 0 || n < 20 || n > len(buf) {
		return flowTuple{}, false
	}
	if int(binary.NativeEndian.Uint32(buf[:4])) != n || binary.NativeEndian.Uint16(buf[4:6]) != ctNew || binary.NativeEndian.Uint32(buf[8:12]) != 1 || buf[16] != msg[16] {
		return flowTuple{}, false
	}
	return parseConntrack(buf[20:n], observed)
}

// ctField rejects truncated or duplicate attributes rather than correlating a
// partial tuple. Scalar address and port payloads use network byte order.
func ctField(attrs []byte, kind uint16) []byte {
	var result []byte
	for len(attrs) > 0 {
		if len(attrs) < 4 {
			return nil
		}
		n := int(binary.NativeEndian.Uint16(attrs))
		aligned := (n + 3) &^ 3
		if n < 4 || aligned > len(attrs) {
			return nil
		}
		if binary.NativeEndian.Uint16(attrs[2:])&0x3fff == kind {
			if result != nil {
				return nil
			}
			result = attrs[4:n]
		}
		attrs = attrs[aligned:]
	}
	return result
}

func parseCTTuple(raw []byte, example flowTuple) (flowTuple, bool) {
	ip, proto := ctField(raw, ctTupleIP), ctField(raw, ctTupleProto)
	addr := uint16(1)
	if example.local.Addr().Is6() {
		addr = 3
	}
	src, ok := netip.AddrFromSlice(ctField(ip, addr))
	dst, ok2 := netip.AddrFromSlice(ctField(ip, addr+1))
	sp, dp := ctField(proto, 2), ctField(proto, 3)
	transport := byte(unix.IPPROTO_TCP)
	if example.network == "udp" {
		transport = unix.IPPROTO_UDP
	}
	if !ok || !ok2 || src.BitLen() != example.local.Addr().BitLen() || dst.BitLen() != src.BitLen() || len(sp) != 2 || len(dp) != 2 || !bytes.Equal(ctField(proto, 1), []byte{transport}) {
		return flowTuple{}, false
	}
	return flowTuple{example.network, netip.AddrPortFrom(src, binary.BigEndian.Uint16(sp)), netip.AddrPortFrom(dst, binary.BigEndian.Uint16(dp))}, true
}

func parseConntrack(attrs []byte, observed flowTuple) (flowTuple, bool) {
	reply, ok := parseCTTuple(ctField(attrs, ctReply), observed)
	if !ok || reply != reverseTuple(observed) {
		return flowTuple{}, false
	}
	original, ok := parseCTTuple(ctField(attrs, ctOriginal), observed)
	return original, ok && original.local != observed.local && original.local.Port() != 0 && original.peer.Port() != 0
}
