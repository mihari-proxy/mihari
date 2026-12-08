//go:build !linux

package platform

import "context"

// SupportsTrafficNamespaces reports whether the resolver can inspect other local network namespaces.
const SupportsTrafficNamespaces = false

// TrafficProcessResolver provides batched traffic attribution for one collector.
type TrafficProcessResolver struct{}

// Refresh advances Linux namespace discovery on platforms that support it.
func (*TrafficProcessResolver) Refresh(context.Context) uint64 { return 0 }

func (*TrafficProcessResolver) lookupContainers(context.Context, []TrafficProcessRequest, map[string]TrafficProcessMatch) {
}
