package frontend

import (
	"context"
	"log/slog"
)

// WorkloadRelay returns what a GKE node's or Cloud Build worker's config
// needs for its Workload front-end relay: the address of WorkloadEndpoint
// on the services network (from addr, such as netplane.Plane.Addr) and the
// Google hostnames hosts lists, which its DNS relay answers with the
// metadata address. It returns "" and nil when the front end is not
// configured (hosts is nil) or its address fails. addr is called either
// way, as the configs did before (#1276).
//
// When the address fails while the front end is configured, the node or
// worker still starts, but without the relay, so its workloads' Google API
// calls become Escaped requests. WorkloadRelay warns about that on log,
// which names the node or worker (log.With), under the calling service's
// prefix, such as "gke".
func WorkloadRelay(ctx context.Context, addr func(context.Context, string) (string, error), hosts func() []string, log *slog.Logger, prefix string) (string, []string) {
	fe, err := addr(ctx, WorkloadEndpoint)
	if hosts == nil {
		return "", nil
	}
	if err != nil {
		log.Warn(prefix+": Workload front-end relay unavailable; its workloads' Google API calls become Escaped requests", "err", err)
		return "", nil
	}
	return fe, hosts()
}
