//go:build darwin && cgo

package fsevents

/*
#include <stdint.h>
*/
import "C"

import "runtime/cgo"

//export fseventsEvent
func fseventsEvent(h C.uintptr_t, path *C.char, flags C.uint32_t) {
	if sink, ok := cgo.Handle(h).Value().(func(string, uint32)); ok {
		sink(C.GoString(path), uint32(flags))
	}
}
