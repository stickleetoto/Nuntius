package platform

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

// Windows offers ICMP echo to every user through iphlpapi. It reports status
// codes, so "TTL expired" and "unreachable" need no text parsing.
var (
	iphlpapi        = syscall.NewLazyDLL("iphlpapi.dll")
	icmpCreateFile  = iphlpapi.NewProc("IcmpCreateFile")
	icmp6CreateFile = iphlpapi.NewProc("Icmp6CreateFile")
	icmpCloseHandle = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSendEcho    = iphlpapi.NewProc("IcmpSendEcho")
	icmp6SendEcho2  = iphlpapi.NewProc("Icmp6SendEcho2")
)

// IP_STATUS codes from ipexport.h.
const (
	ipSuccess        = 0
	ipStatusBase     = 11000
	ipReqTimedOut    = 11010
	ipGeneralFailure = 11050

	echoPayload     = 32
	echoReplyBuffer = 256 // reply header, payload and room for an ICMP error
)

type nativePathProbe struct{ commandPathProbe }

// NewNativePathProbe pings through the Windows API. Traces still use tracert.
func NewNativePathProbe() (port.PathProbe, error) {
	if err := icmpSendEcho.Find(); err != nil {
		return nil, err
	}
	return &nativePathProbe{}, nil
}

func (p *nativePathProbe) Ping(ctx context.Context, address netip.Addr, count int, timeout time.Duration) (model.PingResult, error) {
	result := model.PingResult{Method: "native"}
	err := collectSamples(ctx, &result, count, func() model.PingSample {
		// The call cannot be interrupted. After a cancellation it ends on its own
		// within timeout, and nobody reads its result.
		done := make(chan model.PingSample, 1)
		go func() { done <- nativeEcho(address, timeout) }()
		select {
		case sample := <-done:
			return sample
		case <-ctx.Done():
			return model.PingSample{Status: model.ProbeNoReply}
		}
	})
	return result, err
}

// nativeEcho sends one echo request.
func nativeEcho(address netip.Addr, timeout time.Duration) model.PingSample {
	create, millis := icmpCreateFile, uintptr(timeout.Milliseconds())
	if address.Is6() {
		create = icmp6CreateFile
	}
	handle, _, _ := create.Call()
	if syscall.Handle(handle) == syscall.InvalidHandle {
		return model.PingSample{Status: model.ProbeSendFailed}
	}
	defer icmpCloseHandle.Call(handle)

	payload := make([]byte, echoPayload)
	reply := make([]uint64, echoReplyBuffer/8) // aligned for the reply structure
	size := uintptr(len(reply) * 8)
	var replies uintptr
	var callErr error
	if address.Is6() {
		source := syscall.RawSockaddrInet6{Family: syscall.AF_INET6}
		target := syscall.RawSockaddrInet6{Family: syscall.AF_INET6, Addr: address.As16(), Scope_id: scopeID(address)}
		replies, _, callErr = icmp6SendEcho2.Call(handle, 0, 0, 0, uintptr(unsafe.Pointer(&source)), uintptr(unsafe.Pointer(&target)),
			uintptr(unsafe.Pointer(&payload[0])), echoPayload, 0, uintptr(unsafe.Pointer(&reply[0])), size, millis)
	} else {
		raw := address.As4()
		replies, _, callErr = icmpSendEcho.Call(handle, uintptr(binary.NativeEndian.Uint32(raw[:])),
			uintptr(unsafe.Pointer(&payload[0])), echoPayload, 0, uintptr(unsafe.Pointer(&reply[0])), size, millis)
	}
	if replies == 0 {
		var code syscall.Errno
		errors.As(callErr, &code)
		return echoSample(uint32(code), 0, netip.Addr{}, address)
	}
	data := unsafe.Slice((*byte)(unsafe.Pointer(&reply[0])), size)
	status, rtt, responder := readEchoReply(data, address.Is6())
	return echoSample(status, rtt, responder, address)
}

// readEchoReply reads ICMP_ECHO_REPLY, or ICMPV6_ECHO_REPLY whose packed 26-byte
// address is followed by two bytes of padding.
func readEchoReply(data []byte, v6 bool) (status, rtt uint32, responder netip.Addr) {
	if v6 {
		// The address is stored as eight 16-bit groups in network byte order.
		return binary.NativeEndian.Uint32(data[28:]), binary.NativeEndian.Uint32(data[32:]), netip.AddrFrom16([16]byte(data[6:22]))
	}
	return binary.NativeEndian.Uint32(data[4:]), binary.NativeEndian.Uint32(data[8:]), netip.AddrFrom4([4]byte(data[:4]))
}

func echoSample(status, rtt uint32, responder, target netip.Addr) model.PingSample {
	switch {
	case status == ipSuccess && responder == target.WithZone(""):
		if rtt == 0 { // the API counts whole milliseconds
			half := 0.5
			return model.PingSample{Success: true, Status: model.ProbeReply, RTT: model.RTT{RTTMS: &half, RTTBelowMS: 1}}
		}
		value := float64(rtt)
		return model.PingSample{Success: true, Status: model.ProbeReply, RTT: model.RTT{RTTMS: &value}}
	case status == ipReqTimedOut:
		return model.PingSample{Status: model.ProbeNoReply}
	case responder.IsValid() && !responder.IsUnspecified():
		return model.PingSample{Status: model.ProbeICMPError, Responder: responder.String()}
	case status > ipStatusBase && status < ipGeneralFailure:
		return model.PingSample{Status: model.ProbeICMPError}
	}
	return model.PingSample{Status: model.ProbeSendFailed}
}

func scopeID(address netip.Addr) uint32 {
	if id, err := strconv.ParseUint(address.Zone(), 10, 32); err == nil {
		return uint32(id)
	}
	if link, err := net.InterfaceByName(address.Zone()); err == nil {
		return uint32(link.Index)
	}
	return 0
}
