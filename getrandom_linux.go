//go:build linux && (amd64 || arm64)

package main

import (
	"errors"
	"log"
	"os"
	"syscall"
	"unsafe"
)

// getrandomFallbackLib is built into the image by the Dockerfile. It gives
// git random bytes from /dev/urandom on kernels without getrandom().
const getrandomFallbackLib = "/usr/local/lib/clonarr/getrandom-fallback.so"

// useGetrandomFallback checks whether the kernel answers the getrandom()
// call. When it does not (Linux older than 3.17), every git command clonarr runs from now on loads the fallback
// library, so cloning and updating the TRaSH guides still works. Clonarr
// itself does not need it: Go reads /dev/urandom on its own.
func useGetrandomFallback() {
	var b [1]byte
	_, _, errno := syscall.Syscall(sysGetrandom, uintptr(unsafe.Pointer(&b[0])), 1, 1 /* GRND_NONBLOCK */)
	if errno != syscall.ENOSYS {
		return
	}
	if _, err := os.Stat(getrandomFallbackLib); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			log.Printf("Warning: this kernel has no getrandom() call and %s is missing; git may fail to fetch the TRaSH guides", getrandomFallbackLib)
		}
		return
	}
	if err := os.Setenv("LD_PRELOAD", getrandomFallbackLib); err != nil {
		log.Printf("Warning: could not enable the getrandom() fallback for git: %v", err)
		return
	}
	log.Printf("This kernel has no getrandom() call; git will read random bytes from /dev/urandom instead")
}
