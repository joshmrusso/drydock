package broken

import "os"

// Cleanup removes path. Fault (lint, errcheck only): the error from os.Remove is ignored.
func Cleanup(path string) {
	os.Remove(path)
}
