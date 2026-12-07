//go:build linux || darwin

package platform

func trafficExecutableEqual(a, b string) bool { return a == b }
