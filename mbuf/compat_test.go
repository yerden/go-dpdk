package mbuf

import (
	"bytes"
	"fmt"
	"runtime"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/require"
	"github.com/yerden/go-dpdk/common"
	"github.com/yerden/go-dpdk/eal"
	"github.com/yerden/go-dpdk/internal/mbuftest"
	"github.com/yerden/go-dpdk/mempool"
)

var poolSequence uint64

func newTestPool(t testing.TB, count uint32) *mempool.Mempool {
	t.Helper()
	eal.InitOnceSafe("test-mbuf", 1)
	name := fmt.Sprintf("mbuf_compat_%d", atomic.AddUint64(&poolSequence, 1))
	pool, err := mempool.CreateMbufPool(name, count, 2048,
		mempool.OptPrivateDataSize(32), mempool.OptCacheSize(0))
	require.NoError(t, err)
	t.Cleanup(pool.Free)
	return pool
}

func newTestMbuf(t testing.TB, pool *mempool.Mempool) *Mbuf {
	t.Helper()
	m := PktMbufAlloc(pool)
	require.NotNil(t, m)
	t.Cleanup(m.PktMbufFree)
	return m
}

func checkCView(t *testing.T, m *Mbuf) {
	t.Helper()
	s := mbuftest.Inspect(unsafe.Pointer(m))
	require.Equal(t, s.Size, unsafe.Sizeof(*m))
	require.Zero(t, uintptr(unsafe.Pointer(m))%s.Alignment)
	require.Equal(t, s.Headroom, m.HeadRoomSize())
	require.Equal(t, s.Tailroom, m.TailRoomSize())
	require.Equal(t, s.BufLen, m.BufLen())
	require.Equal(t, int(s.DataLen), len(m.Data()))
	require.Equal(t, len(m.Data()), cap(m.Data()))
	require.Equal(t, s.PktLen, m.PktLen())
	require.Equal(t, s.RSS, m.HashRss())
	require.Equal(t, s.Next, unsafe.Pointer(m.Next()))
	require.Equal(t, s.PrivSize, m.PrivSize())
	var priv common.CStruct
	m.PrivData(&priv)
	require.Equal(t, s.Priv, priv.Ptr)
	require.Equal(t, int(s.PrivSize), priv.Len)
	if len(m.Data()) != 0 {
		require.Equal(t, s.Data, unsafe.Pointer(&m.Data()[0]))
		require.Equal(t, s.First, m.Data()[0])
	}
}

func TestMbufCView(t *testing.T) {
	for _, length := range []int{0, 1, 64, 257} {
		t.Run(fmt.Sprint(length), func(t *testing.T) {
			m := newTestMbuf(t, newTestPool(t, 7))
			payload := bytes.Repeat([]byte{0xa5}, length)
			if length != 0 {
				require.NoError(t, m.PktMbufAppend(payload))
			}
			mbuftest.SetRSS(unsafe.Pointer(m), 0xdeadbeef)
			require.Equal(t, uint32(0xdeadbeef), m.HashRss())
			require.Equal(t, payload, m.Data())
			checkCView(t, m)
			if length != 0 {
				m.Data()[0] = 0x42
				require.Equal(t, byte(0x42), mbuftest.Inspect(unsafe.Pointer(m)).First)
			}
		})
	}
}

func TestMbufAdjustedData(t *testing.T) {
	m := newTestMbuf(t, newTestPool(t, 7))
	payload := make([]byte, 97)
	for i := range payload {
		payload[i] = byte(i)
	}
	require.NoError(t, m.PktMbufAppend(payload))
	headroom := m.HeadRoomSize()
	require.True(t, mbuftest.Adjust(unsafe.Pointer(m), 13))
	require.Equal(t, headroom+13, m.HeadRoomSize())
	require.Equal(t, payload[13:], m.Data())
	checkCView(t, m)
	// Catch truncation of pkt_len to a segment's 16-bit length.
	mbuftest.SetPacketLength(unsafe.Pointer(m), 0x12345678)
	require.Equal(t, uint32(0x12345678), m.PktLen())
	m.PktMbufReset()
	checkCView(t, m)
}

func TestMbufChainView(t *testing.T) {
	pool := newTestPool(t, 7)
	head := newTestMbuf(t, pool)
	tail := PktMbufAlloc(pool)
	require.NotNil(t, tail)
	// Until chaining succeeds the tail is still owned by this test.
	ownedTail := tail
	t.Cleanup(func() {
		if ownedTail != nil {
			ownedTail.PktMbufFree()
		}
	})
	require.NoError(t, head.PktMbufAppend([]byte("head")))
	require.NoError(t, tail.PktMbufAppend([]byte("tail-data")))
	require.Zero(t, mbuftest.Chain(unsafe.Pointer(head), unsafe.Pointer(tail)))
	ownedTail = nil
	require.Equal(t, tail, head.Next())
	require.Equal(t, uint32(13), head.PktLen())
	require.Equal(t, []byte("head"), head.Data())
	require.Equal(t, []byte("tail-data"), tail.Data())
	checkCView(t, head)
	checkCView(t, tail)
}

func TestMbufCloneOwnership(t *testing.T) {
	pool := newTestPool(t, 7)
	m := PktMbufAlloc(pool)
	require.NotNil(t, m)
	t.Cleanup(func() {
		if m != nil {
			m.PktMbufFree()
		}
	})
	require.NoError(t, m.PktMbufAppend([]byte("retained")))
	clone := m.PktMbufClone(pool)
	require.NotNil(t, clone)
	t.Cleanup(func() {
		if clone != nil {
			clone.PktMbufFree()
		}
	})
	require.Equal(t, uint16(2), m.RefCntRead())
	m.PktMbufFree()
	m = nil
	require.Equal(t, []byte("retained"), clone.Data())
	checkCView(t, clone)
	clone.PktMbufFree()
	clone = nil
	require.Zero(t, pool.InUseCount())
}

func TestAllocResetAndAppendFailure(t *testing.T) {
	pool := newTestPool(t, 1)
	// This fits uint16_t but exceeds the pool's data room, even without headroom.
	payload := bytes.Repeat([]byte{0x5a}, 2049)
	var data common.CStruct
	data.Init(unsafe.Pointer(&payload[0]), len(payload))
	for i := 0; i < 3; i++ {
		m := AllocResetAndAppend(pool, &data)
		if m != nil {
			m.PktMbufFree()
			t.Fatal("oversized append succeeded")
		}
		require.Zero(t, pool.InUseCount(), "failed append leaked an mbuf")
	}
	data.Len = 1
	m := AllocResetAndAppend(pool, &data)
	require.NotNil(t, m, "pool must remain usable after failed appends")
	t.Cleanup(m.PktMbufFree)
	require.Equal(t, []byte{0x5a}, m.Data())
	// A full pool must fail allocation without changing existing ownership.
	require.Nil(t, AllocResetAndAppend(pool, &data))
	require.Equal(t, 1, pool.InUseCount())
	runtime.KeepAlive(payload)
}

func TestMbufGettersOverhead(t *testing.T) {
	m := newTestMbuf(t, newTestPool(t, 7))
	require.NoError(t, m.PktMbufAppend(bytes.Repeat([]byte{0x42}, 64)))
	var total uint64
	read := func() {
		total += uint64(len(m.Data())) + uint64(m.PktLen()) + uint64(m.HashRss()) +
			uint64(m.HeadRoomSize()) + uint64(m.TailRoomSize()) + uint64(m.BufLen())
	}
	before := runtime.NumCgoCall()
	for i := 0; i < 1000; i++ {
		read()
	}
	after := runtime.NumCgoCall()
	require.Equal(t, before, after, "getters must not introduce CGO calls")
	require.Zero(t, testing.AllocsPerRun(1000, read), "getters must not allocate")
	require.NotZero(t, total)
}
