//go:build darwin && cgo

package machine

/*
#cgo LDFLAGS: -framework IOKit
#include <IOKit/IOKitLib.h>
#include <stdint.h>
#include <string.h>

typedef struct {
	uint8_t major, minor, build, reserved;
	uint16_t release;
} smc_version;

typedef struct {
	uint16_t version, length;
	uint32_t cpu, gpu, mem;
} smc_limits;

typedef struct {
	uint32_t size, type;
	uint8_t attributes;
} smc_info;

typedef struct {
	uint32_t key;
	smc_version version;
	smc_limits limits;
	smc_info info;
	uint8_t result, status, command;
	uint32_t index;
	uint8_t bytes[32];
} smc_data;

_Static_assert(sizeof(smc_data) == 80, "the SMC driver takes 80 bytes");

enum {
	smc_selector = 2,
	smc_read_value = 5,
	smc_key_by_index = 8,
	smc_read_info = 9,
	smc_type_float = 'flt ',
	smc_key_count = '#KEY',
};

static kern_return_t smc_open(io_connect_t *conn) {
	io_iterator_t found = 0;
	kern_return_t res = IOServiceGetMatchingServices(MACH_PORT_NULL, IOServiceMatching("AppleSMC"), &found);
	if (res != KERN_SUCCESS) return res;
	res = kIOReturnNotFound;
	io_service_t service;
	while (res == kIOReturnNotFound && (service = IOIteratorNext(found)) != 0) {
		io_name_t name;
		if (IORegistryEntryGetName(service, name) == KERN_SUCCESS && strcmp(name, "AppleSMCKeysEndpoint") == 0) {
			res = IOServiceOpen(service, mach_task_self(), 0, conn);
		}
		IOObjectRelease(service);
	}
	IOObjectRelease(found);
	return res;
}

static kern_return_t smc_call(io_connect_t conn, const smc_data *in, smc_data *out) {
	size_t size = sizeof(*out);
	memset(out, 0, size);
	kern_return_t res = IOConnectCallStructMethod(conn, smc_selector, in, sizeof(*in), out, &size);
	if (res != KERN_SUCCESS) return res;
	return out->result == 0 ? KERN_SUCCESS : kIOReturnError;
}

// smc_value reads a four-byte value; a nonzero type is the only one it takes.
static kern_return_t smc_value(io_connect_t conn, uint32_t key, uint32_t type, uint8_t bytes[4]) {
	smc_data in = {.key = key, .command = smc_read_info}, out;
	kern_return_t res = smc_call(conn, &in, &out);
	if (res != KERN_SUCCESS) return res;
	if (out.info.size != 4 || (type != 0 && out.info.type != type)) return kIOReturnUnsupported;
	in.info = out.info;
	in.command = smc_read_value;
	res = smc_call(conn, &in, &out);
	if (res == KERN_SUCCESS) memcpy(bytes, out.bytes, 4);
	return res;
}

static kern_return_t smc_count(io_connect_t conn, uint32_t *count) {
	uint8_t b[4];
	kern_return_t res = smc_value(conn, smc_key_count, 0, b);
	if (res == KERN_SUCCESS) *count = (uint32_t)b[0] << 24 | (uint32_t)b[1] << 16 | (uint32_t)b[2] << 8 | b[3];
	return res;
}

static kern_return_t smc_key(io_connect_t conn, uint32_t index, uint32_t *key) {
	smc_data in = {.command = smc_key_by_index, .index = index}, out;
	kern_return_t res = smc_call(conn, &in, &out);
	if (res == KERN_SUCCESS) *key = out.key;
	return res;
}

static kern_return_t smc_float(io_connect_t conn, uint32_t key, float *value) {
	uint8_t b[4];
	kern_return_t res = smc_value(conn, key, smc_type_float, b);
	if (res == KERN_SUCCESS) memcpy(value, b, 4);
	return res;
}
*/
import "C"

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
)

var (
	errOpen  = errors.New("cannot open")
	errCount = errors.New("cannot count the keys")
)

// readCPUTemps reads every CPU temperature key in °C; a key that cannot be read is left out.
func readCPUTemps(ctx context.Context) ([]float64, error) {
	var conn C.io_connect_t
	if res := C.smc_open(&conn); res != C.KERN_SUCCESS {
		return nil, fmt.Errorf("%w: %#x", errOpen, uint32(res))
	}

	defer C.IOServiceClose(conn)

	var count C.uint32_t
	if res := C.smc_count(conn, &count); res != C.KERN_SUCCESS {
		return nil, fmt.Errorf("%w: %#x", errCount, uint32(res))
	}

	var temps []float64

	for i := range count {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("read the SMC keys: %w", err)
		}

		var key C.uint32_t
		if C.smc_key(conn, i, &key) != C.KERN_SUCCESS || !isCPUKey(keyName(uint32(key))) {
			continue
		}

		var value C.float
		if C.smc_float(conn, key, &value) == C.KERN_SUCCESS {
			temps = append(temps, float64(value))
		}
	}

	return temps, nil
}

func keyName(key uint32) string { return string(binary.BigEndian.AppendUint32(nil, key)) }
