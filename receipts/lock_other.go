//go:build !(darwin || dragonfly || freebsd || linux || netbsd || openbsd || windows)

package receipts

import "os"

// tryLock never succeeds here: the file is not rotated, and stops growing at
// twice its limit.
func tryLock(*os.File) bool { return false }
