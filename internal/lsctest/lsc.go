// Package lsctest exercises the ethdev LSC callback with synthetic events.
package lsctest

/*
#cgo pkg-config: libdpdk
#include "../../ethdev/lsc_telemetry.h"

static void *
alloc_counter(void)
{
	lsc_counter_t *counter = malloc(sizeof(*counter));
	if (counter != NULL)
		*counter = (lsc_counter_t){0};
	return counter;
}

static uint64_t
read_counter(void *counter)
{
	return lsc_counter_read(counter);
}

static void
dispatch_events(void *counter, enum rte_eth_event_type event, unsigned int count)
{
	for (unsigned int i = 0; i < count; i++)
		lsc_counters_callback(0, event, counter, NULL);
}
*/
import "C"

import "sync"

// CountEvents returns the count after non-LSC events and after concurrent LSC
// events. Each worker dispatches callbacks to the same C counter.
func CountEvents(workers, events uint) (before, after uint64, ok bool) {
	counter := C.alloc_counter()
	if counter == nil {
		return 0, 0, false
	}
	defer C.free(counter)

	C.dispatch_events(counter, C.RTE_ETH_EVENT_UNKNOWN, C.uint(events))
	before = uint64(C.read_counter(counter))

	var wg sync.WaitGroup
	wg.Add(int(workers))
	for i := uint(0); i < workers; i++ {
		go func() {
			defer wg.Done()
			C.dispatch_events(counter, C.RTE_ETH_EVENT_INTR_LSC, C.uint(events))
		}()
	}
	wg.Wait()

	return before, uint64(C.read_counter(counter)), true
}
