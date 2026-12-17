// Package clean is a fixture with one injected fault per file (see faults.json).
package broken

// Add returns a + b.
func Add(a, b int) int {
	return a + b
}
