// Package dnsprobe sends single DNS queries to chosen resolvers. The standard
// library cannot report response codes or query a given server directly.
package dnsprobe

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"strings"

	"nuntius/internal/core/model"
)

const (
	headerSize    = 12
	classIN       = 1
	typeA         = 1
	typeCNAME     = 5
	rcodeNoName   = 3
	typeAAAA      = 28
	maxNameLength = 255 // encoded, including the root label
	maxAliases    = 16
	maxAddresses  = 64

	flagResponse  = 0x8000
	flagTruncated = 0x0200
	flagRecursion = 0x0100
	opcodeMask    = 0x7800
)

var (
	errMalformed = errors.New("malformed DNS message")
	// errNoStream means that a cut UDP answer could not be fetched over TCP.
	errNoStream = errors.New("no answer over TCP")
	// errNotOurs marks a message that does not answer the query. It may be a
	// late reply or a forgery, so the client keeps waiting.
	errNotOurs = errors.New("message does not match the query")
)

type answer struct {
	rcode     int
	truncated bool
	addresses []netip.Addr
}

func typeCode(t model.DNSRecordType) uint16 {
	if t == model.DNSTypeAAAA {
		return typeAAAA
	}
	return typeA
}

// encodeName returns the lower-case wire form of a host name.
func encodeName(name string) (string, error) {
	var out strings.Builder
	for _, label := range strings.Split(strings.TrimSuffix(name, "."), ".") {
		if label == "" || len(label) > 63 {
			return "", errors.New("invalid DNS name")
		}
		out.WriteByte(byte(len(label)))
		out.WriteString(strings.ToLower(label))
	}
	out.WriteByte(0)
	if out.Len() > maxNameLength {
		return "", errors.New("DNS name is too long")
	}
	return out.String(), nil
}

func buildQuery(id uint16, name string, code uint16) []byte {
	out := make([]byte, headerSize, headerSize+len(name)+4)
	binary.BigEndian.PutUint16(out[0:], id)
	binary.BigEndian.PutUint16(out[2:], flagRecursion)
	binary.BigEndian.PutUint16(out[4:], 1)
	out = append(out, name...)
	out = binary.BigEndian.AppendUint16(out, code)
	return binary.BigEndian.AppendUint16(out, classIN)
}

// parseResponse checks that msg answers the given question and collects the
// addresses that belong to the name or its aliases.
func parseResponse(msg []byte, id uint16, name string, code uint16) (answer, error) {
	if len(msg) < headerSize || binary.BigEndian.Uint16(msg) != id {
		return answer{}, errNotOurs
	}
	flags := binary.BigEndian.Uint16(msg[2:])
	if flags&flagResponse == 0 || flags&opcodeMask != 0 {
		return answer{}, errNotOurs
	}
	questions, rcode := binary.BigEndian.Uint16(msg[4:]), int(flags&0xf)
	if questions == 0 && rcode != 0 && rcode != rcodeNoName {
		// A server that refuses a query may leave the question out.
		return answer{rcode: rcode}, nil
	}
	if questions != 1 {
		return answer{}, errNotOurs
	}
	asked, at, err := readName(msg, headerSize)
	if err != nil || len(msg) < at+4 {
		return answer{}, errMalformed
	}
	if asked != name || binary.BigEndian.Uint16(msg[at:]) != code || binary.BigEndian.Uint16(msg[at+2:]) != classIN {
		return answer{}, errNotOurs
	}
	out := answer{rcode: rcode, truncated: flags&flagTruncated != 0}
	if out.truncated {
		return out, nil // the caller repeats the query over TCP
	}

	type record struct {
		owner   string
		address netip.Addr
	}
	var records []record
	aliases := map[string]string{}
	at += 4
	for range binary.BigEndian.Uint16(msg[6:]) {
		owner, next, err := readName(msg, at)
		if err != nil || len(msg) < next+10 {
			return answer{}, errMalformed
		}
		kind, class := binary.BigEndian.Uint16(msg[next:]), binary.BigEndian.Uint16(msg[next+2:])
		start := next + 10
		at = start + int(binary.BigEndian.Uint16(msg[next+8:]))
		if at > len(msg) {
			return answer{}, errMalformed
		}
		switch {
		case class != classIN:
		case kind == typeCNAME:
			target, end, err := readName(msg, start)
			if err != nil || end != at {
				return answer{}, errMalformed
			}
			aliases[owner] = target
		case kind == code:
			address, ok := netip.AddrFromSlice(msg[start:at])
			if !ok || address.Is4() != (code == typeA) {
				return answer{}, errMalformed
			}
			records = append(records, record{owner, address})
		}
	}
	owners := map[string]bool{name: true}
	for current := name; len(owners) <= maxAliases; {
		target, ok := aliases[current]
		if !ok || owners[target] {
			break
		}
		owners[target] = true
		current = target
	}
	for _, r := range records {
		if owners[r.owner] && len(out.addresses) < maxAddresses {
			out.addresses = append(out.addresses, r.address)
		}
	}
	return out, nil
}

// readName decodes a name that may use compression and returns the offset after
// it. Every pointer must lead further back, so decoding always ends.
func readName(msg []byte, at int) (string, int, error) {
	var out []byte
	next, limit := -1, at
	for {
		if at >= len(msg) {
			return "", 0, errMalformed
		}
		size := int(msg[at])
		switch {
		case size == 0:
			if next < 0 {
				next = at + 1
			}
			return string(append(out, 0)), next, nil
		case size&0xc0 == 0xc0:
			if at+1 >= len(msg) {
				return "", 0, errMalformed
			}
			target := (size&0x3f)<<8 | int(msg[at+1])
			if target >= limit {
				return "", 0, errMalformed
			}
			if next < 0 {
				next = at + 2
			}
			at, limit = target, target
		case size > 63 || at+1+size > len(msg) || len(out)+1+size+1 > maxNameLength:
			return "", 0, errMalformed
		default:
			out = append(out, msg[at])
			for _, c := range msg[at+1 : at+1+size] {
				if 'A' <= c && c <= 'Z' {
					c += 'a' - 'A'
				}
				out = append(out, c)
			}
			at += 1 + size
		}
	}
}
