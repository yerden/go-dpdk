// Package mbuftest provides C reference operations for mbuf regression tests.
package mbuftest

/*
#cgo pkg-config: libdpdk
#include <stddef.h>
#include <rte_mbuf.h>

struct mbuf_snapshot {
	size_t size;
	size_t alignment;
	uint16_t headroom, tailroom, buf_len, data_len, priv_size;
	uint32_t pkt_len, rss;
	void *data, *priv;
	struct rte_mbuf *next;
	uint8_t first;
};

static struct mbuf_snapshot inspect_mbuf(struct rte_mbuf *m)
{
	struct mbuf_snapshot s = {
		.size = sizeof(*m),
		.alignment = __alignof__(struct rte_mbuf),
		.headroom = rte_pktmbuf_headroom(m),
		.tailroom = rte_pktmbuf_tailroom(m),
		.buf_len = m->buf_len,
		.data_len = m->data_len,
		.priv_size = m->priv_size,
		.pkt_len = m->pkt_len,
		.rss = m->hash.rss,
		.data = rte_pktmbuf_mtod(m, void *),
		.priv = rte_mbuf_to_priv(m),
		.next = m->next,
	};
	if (m->data_len != 0)
		s.first = *rte_pktmbuf_mtod(m, uint8_t *);
	return s;
}

static void set_rss(struct rte_mbuf *m, uint32_t rss) { m->hash.rss = rss; }
static void set_packet_length(struct rte_mbuf *m, uint32_t n) { m->pkt_len = n; }
*/
import "C"

import "unsafe"

// Snapshot contains values read by C, independently of Go field offsets.
type Snapshot struct {
	Size, Alignment                               uintptr
	Headroom, Tailroom, BufLen, DataLen, PrivSize uint16
	PktLen, RSS                                   uint32
	Data, Priv, Next                              unsafe.Pointer
	First                                         byte
}

// Inspect reads an allocated mbuf through the C API and C field access.
func Inspect(p unsafe.Pointer) Snapshot {
	s := C.inspect_mbuf((*C.struct_rte_mbuf)(p))
	return Snapshot{
		Size: uintptr(s.size), Alignment: uintptr(s.alignment),
		Headroom: uint16(s.headroom), Tailroom: uint16(s.tailroom),
		BufLen: uint16(s.buf_len), DataLen: uint16(s.data_len), PrivSize: uint16(s.priv_size),
		PktLen: uint32(s.pkt_len), RSS: uint32(s.rss),
		Data: s.data, Priv: s.priv, Next: unsafe.Pointer(s.next), First: byte(s.first),
	}
}

// SetRSS writes the union member through C.
func SetRSS(p unsafe.Pointer, rss uint32) {
	C.set_rss((*C.struct_rte_mbuf)(p), C.uint32_t(rss))
}

// SetPacketLength seeds the full-width length field for a getter test.
// Restore normal packet metadata before using packet operations on the mbuf.
func SetPacketLength(p unsafe.Pointer, n uint32) {
	C.set_packet_length((*C.struct_rte_mbuf)(p), C.uint32_t(n))
}

// Adjust removes bytes from the start of a segment without copying.
func Adjust(p unsafe.Pointer, n uint16) bool {
	return C.rte_pktmbuf_adj((*C.struct_rte_mbuf)(p), C.uint16_t(n)) != nil
}

// Chain transfers ownership of tail to head on success.
func Chain(head, tail unsafe.Pointer) int {
	return int(C.rte_pktmbuf_chain((*C.struct_rte_mbuf)(head), (*C.struct_rte_mbuf)(tail)))
}
