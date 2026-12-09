//go:build linux && !nogui && cgo

package gui

/*
#include <malloc.h>
*/
import "C"

func trimOSMemory() {
	C.malloc_trim(0)
}
