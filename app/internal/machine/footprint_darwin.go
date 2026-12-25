//go:build darwin && cgo

package machine

/*
#include <libproc.h>
#include <stdint.h>
#include <sys/resource.h>

static int footprint(int pid, uint64_t *out) {
	struct rusage_info_v0 info;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V0, (rusage_info_t *)&info) != 0) {
		return -1;
	}
	*out = info.ri_phys_footprint;
	return 0;
}
*/
import "C"

// Footprint is pid's physical memory footprint; ok is false for a gone or unreadable process.
func Footprint(pid int) (bytes uint64, ok bool) {
	var out C.uint64_t
	if C.footprint(C.int(pid), &out) != 0 {
		return 0, false
	}

	return uint64(out), true
}
