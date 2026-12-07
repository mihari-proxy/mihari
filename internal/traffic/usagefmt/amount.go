// Package usagefmt formats historical byte counts for display and search.
package usagefmt

import "fmt"

// Amount renders bytes in IEC units, using the same precision at every size.
func Amount(bytes uint64) string {
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	units := [...]string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	unit, divisor := 0, uint64(1024)
	for unit < len(units)-1 && bytes/divisor >= 1024 {
		unit++
		divisor *= 1024
	}
	return fmt.Sprintf("%.1f %s", float64(bytes)/float64(divisor), units[unit])
}
