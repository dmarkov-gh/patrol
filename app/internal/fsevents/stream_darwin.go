//go:build darwin && cgo

package fsevents

/*
#cgo LDFLAGS: -framework CoreServices
#include <CoreServices/CoreServices.h>
#include <dispatch/dispatch.h>
#include <stdint.h>
#include <stdlib.h>

extern void fseventsEvent(uintptr_t h, char *path, uint32_t flags);

typedef struct {
	FSEventStreamRef stream;
	dispatch_queue_t queue;
	int started;
} fsevents_watch;

static void fsevents_callback(ConstFSEventStreamRef s, void *info, size_t n, void *paths,
		const FSEventStreamEventFlags flags[], const FSEventStreamEventId ids[]) {
	char **p = (char **)paths;
	for (size_t i = 0; i < n; i++) {
		fseventsEvent((uintptr_t)info, p[i], (uint32_t)flags[i]);
	}
}

static uintptr_t fsevents_open(uintptr_t h, _GoString_ path, double latency) {
	CFStringRef p = CFStringCreateWithBytes(NULL, (const UInt8 *)_GoStringPtr(path), _GoStringLen(path),
		kCFStringEncodingUTF8, false);
	if (p == NULL) return 0;
	CFArrayRef paths = CFArrayCreate(NULL, (const void **)&p, 1, &kCFTypeArrayCallBacks);
	CFRelease(p);
	if (paths == NULL) return 0;
	FSEventStreamContext ctx = {.info = (void *)h};
	FSEventStreamRef s = FSEventStreamCreate(NULL, fsevents_callback, &ctx, paths, kFSEventStreamEventIdSinceNow,
		latency, kFSEventStreamCreateFlagFileEvents);
	CFRelease(paths);
	if (s == NULL) return 0;
	fsevents_watch *w = calloc(1, sizeof(fsevents_watch));
	w->stream = s;
	w->queue = dispatch_queue_create("patrol.fsevents", DISPATCH_QUEUE_SERIAL);
	FSEventStreamSetDispatchQueue(s, w->queue);
	return (uintptr_t)w;
}

static int fsevents_start(uintptr_t h) {
	fsevents_watch *w = (fsevents_watch *)h;
	w->started = FSEventStreamStart(w->stream);
	return w->started;
}

static void fsevents_noop(void *ctx) {}

static void fsevents_close(uintptr_t h) {
	fsevents_watch *w = (fsevents_watch *)h;
	if (w->started) {
		FSEventStreamFlushSync(w->stream);
		FSEventStreamStop(w->stream);
	}
	FSEventStreamInvalidate(w->stream);
	dispatch_sync_f(w->queue, NULL, fsevents_noop);
	FSEventStreamRelease(w->stream);
	dispatch_release(w->queue);
	free(w);
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"runtime/cgo"
)

const latency = 1.0

var errStream = errors.New("fsevents stream")

// Watch hands each file event under path to sink until ctx ends; ctx's own end is no error.
func Watch(ctx context.Context, path string, sink func(path string, flags uint32)) error {
	return watch(ctx, path, sink, func() {})
}

// watch is Watch calling ready once the stream has started.
func watch(ctx context.Context, path string, sink func(string, uint32), ready func()) error {
	h := cgo.NewHandle(sink)
	defer h.Delete()

	w := C.fsevents_open(C.uintptr_t(h), path, C.double(latency))
	if w == 0 {
		return fmt.Errorf("%w: cannot create one on %s", errStream, path)
	}

	defer C.fsevents_close(w)

	if C.fsevents_start(w) == 0 {
		return fmt.Errorf("%w: cannot start one on %s", errStream, path)
	}

	ready()
	<-ctx.Done()

	return nil
}
