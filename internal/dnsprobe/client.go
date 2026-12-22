package dnsprobe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"

	"nuntius/internal/core/model"
)

// Client queries one resolver at a time. Each query uses a new random ID and a
// new socket, whose source port the operating system picks at random.
type Client struct{}

// Query sends one question and waits at most timeout, including a repeat over
// TCP when the UDP response was truncated. It returns an error only for an
// invalid name or when ctx is cancelled.
func (Client) Query(ctx context.Context, server netip.AddrPort, name string, kind model.DNSRecordType, timeout time.Duration) (model.DNSAnswer, error) {
	out := model.DNSAnswer{Type: kind, Transport: "udp"}
	wire, err := encodeName(name)
	if err != nil {
		return out, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	code := typeCode(kind)
	started := time.Now()
	reply, err := exchange(queryCtx, "udp", server, wire, code)
	if err == nil && reply.truncated {
		out.Transport = "tcp"
		reply, err = exchange(queryCtx, "tcp", server, wire, code)
		if err == nil && reply.truncated {
			err = errMalformed
		} else if err != nil && !errors.Is(err, errMalformed) {
			err = errNoStream
		}
	}
	out.DurationMS = float64(time.Since(started).Microseconds()) / 1000
	if ctx.Err() != nil && err != nil {
		return out, ctx.Err()
	}
	out.Outcome = outcome(reply, err)
	if err == nil {
		out.RCode = &reply.rcode
	}
	if out.Outcome == model.DNSAnswered {
		for _, address := range reply.addresses {
			out.Addresses = append(out.Addresses, address.String())
		}
	}
	return out, nil
}

func outcome(reply answer, err error) model.DNSOutcome {
	var network net.Error
	switch {
	case errors.Is(err, errMalformed), errors.Is(err, errNotOurs), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return model.DNSMalformed
	case errors.Is(err, errNoStream):
		return model.DNSTruncated
	case errors.As(err, &network) && network.Timeout():
		return model.DNSTimeout
	case err != nil:
		return model.DNSUnreachable
	}
	switch reply.rcode {
	case 0:
		if len(reply.addresses) == 0 {
			return model.DNSEmpty
		}
		return model.DNSAnswered
	case 2:
		return model.DNSServFail
	case rcodeNoName:
		return model.DNSNoName
	case 5:
		return model.DNSRefused
	}
	return model.DNSOtherCode
}

// dial tries again when the system had no random source port to give. That says
// nothing about the resolver.
func dial(connect func() (net.Conn, error)) (conn net.Conn, err error) {
	for range 5 {
		if conn, err = connect(); !errors.Is(err, errNoPort) {
			break
		}
	}
	return conn, err
}

func exchange(ctx context.Context, network string, server netip.AddrPort, name string, code uint16) (answer, error) {
	conn, err := dial(func() (net.Conn, error) {
		dialer := net.Dialer{Control: randomPort}
		return dialer.DialContext(ctx, network, server.String())
	})
	if err != nil {
		return answer{}, err
	}
	defer conn.Close()
	// An expired deadline ends a blocked read as soon as ctx is done.
	reportUnreachable(conn)
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	var random [2]byte
	if _, err := rand.Read(random[:]); err != nil {
		return answer{}, err
	}
	id := binary.BigEndian.Uint16(random[:])
	query := buildQuery(id, name, code)
	if network == "tcp" {
		return exchangeStream(conn, id, query, name, code)
	}
	if _, err := conn.Write(query); err != nil {
		return answer{}, err
	}
	buffer := make([]byte, 64<<10)
	damaged := false
	for {
		n, err := conn.Read(buffer)
		if err != nil {
			if damaged {
				return answer{}, errMalformed
			}
			return answer{}, err
		}
		reply, err := parseResponse(buffer[:n], id, name, code)
		if err == nil {
			return reply, nil
		}
		damaged = damaged || errors.Is(err, errMalformed)
	}
}

func exchangeStream(conn net.Conn, id uint16, query []byte, name string, code uint16) (answer, error) {
	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(query))), query...)); err != nil {
		return answer{}, err
	}
	var size [2]byte
	if _, err := io.ReadFull(conn, size[:]); err != nil {
		return answer{}, err
	}
	reply := make([]byte, binary.BigEndian.Uint16(size[:]))
	if _, err := io.ReadFull(conn, reply); err != nil {
		return answer{}, err
	}
	return parseResponse(reply, id, name, code)
}
