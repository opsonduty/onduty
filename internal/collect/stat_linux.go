package collect

import (
	"io/fs"
	"syscall"
)

// devOf returns the device a file lives on.
func devOf(info fs.FileInfo) (uint64, bool) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), true //nolint:unconvert // Dev is uint32 on some arches
	}
	return 0, false
}
