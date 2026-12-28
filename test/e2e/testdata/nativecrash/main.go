// Command nativecrash faults inside a C library function called from Go, the
// shape of a crash inside GTK. TestATSPICrashReportNamesTheNativeFrame runs
// it to prove the harness turns such a crash into a native backtrace.
package main

import (
	"io"
	"os"

	"codeberg.org/puregotk/purego"
)

func main() {
	// The harness raises this process's core size limit after starting it;
	// it closes stdin once that is done.
	_, _ = io.Copy(io.Discard, os.Stdin)

	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	puts, err := purego.Dlsym(libc, "puts")
	if err != nil {
		panic(err)
	}
	// Not a mapped address, so puts faults reading its argument.
	purego.SyscallN(puts, 0x50)
}
