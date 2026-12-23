package standin

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
)

// Names is a name server for a test whose code must meet a name that resolves
// as the test says, the way a rebinding name does: public to the check and
// private to the connection. It opens no socket.
type Names struct {
	// Hosts is a host name -> the addresses of its first lookup, of its
	// second, and so on; the last stands for every later one. A name it does
	// not hold has no address.
	Hosts map[string][][]string

	mu    sync.Mutex
	asked map[question]int
}

type question struct {
	name string
	kind uint16
}

// The two kinds of record a lookup of an address asks for.
const (
	recordA    = 1
	recordAAAA = 28
)

// Resolver is a resolver that asks n. Set as net.DefaultResolver it is what
// everything in the process resolves with, so a test that sets it is not
// parallel and puts the old one back.
func (n *Names) Resolver() *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		// A connection that is no packet one is spoken to as DNS over TCP:
		// each message after its length in two bytes.
		client, server := net.Pipe()
		go n.serve(server)
		return client, nil
	}}
}

func (n *Names) serve(c net.Conn) {
	defer c.Close()
	for {
		var size [2]byte
		if _, err := io.ReadFull(c, size[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		a := n.answer(q)
		if a == nil {
			return
		}
		if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...)); err != nil {
			return
		}
	}
}

// answer is the reply to the message q, which asks one question; nil for one
// that cannot be read.
func (n *Names) answer(q []byte) []byte {
	const header = 12
	var labels []string
	at := header
	for {
		if at >= len(q) {
			return nil
		}
		size := int(q[at])
		at++
		if size == 0 {
			break
		}
		if at+size > len(q) {
			return nil
		}
		labels = append(labels, strings.ToLower(string(q[at:at+size])))
		at += size
	}
	if at+4 > len(q) {
		return nil
	}
	kind := binary.BigEndian.Uint16(q[at:])
	var records []byte
	count := uint16(0)
	for _, addr := range n.next(question{strings.Join(labels, "."), kind}) {
		data := net.ParseIP(addr)
		if v4 := data.To4(); v4 != nil {
			data = v4
		}
		if (len(data) == net.IPv4len) != (kind == recordA) {
			continue
		}
		// The name is the question's, by a pointer to it; class IN, no time
		// to keep it.
		records = append(records, 0xc0, header, 0, byte(kind), 0, 1, 0, 0, 0, 0, 0, byte(len(data)))
		records = append(records, data...)
		count++
	}
	a := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1}, byte(count>>8), byte(count), 0, 0, 0, 0)
	a = append(a, q[header:at+4]...)
	return append(a, records...)
}

// next is what q's name resolves to now, counted for each kind apart since one
// lookup asks both.
func (n *Names) next(q question) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	steps := n.Hosts[q.name]
	if len(steps) == 0 || q.kind != recordA && q.kind != recordAAAA {
		return nil
	}
	if n.asked == nil {
		n.asked = map[question]int{}
	}
	step := min(n.asked[q], len(steps)-1)
	n.asked[q]++
	return steps[step]
}
