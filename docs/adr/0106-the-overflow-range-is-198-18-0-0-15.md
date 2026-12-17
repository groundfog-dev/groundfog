# The Overflow range is 198.18.0.0/15

When the container runtime has no default address pool left, groundfog picks a free /24 for a network itself. It took them from `100.64.0.0/10`, carrier-grade NAT space, which is also where Tailscale's addresses are. On a Linux host with Tailscale up, the host could not reach such a network, and nothing said why (#1439). We decided that the Overflow range (CONTEXT.md) is `198.18.0.0/15`, benchmarking space (RFC 2544), and that it replaces `100.64.0.0/10` entirely.

Measured on 2026-12-16 with Docker 29.10.2 and Tailscale 1.106.6, on a throwaway /24 of each range with an HTTP server on it:

| Path | `100.112.241.0/24` | `100.65.7.0/24` | `198.18.7.0/24` | `10.240.200.0/24` |
|---|---|---|---|---|
| Host to container IP | timeout | timeout | ok | ok |
| Host to published `127.0.0.1` port | timeout | timeout | ok | ok |
| Container to host gateway | 100% loss | 100% loss | ok | ok |
| Container to container | ok | ok | ok | ok |
| Container to internet | ok | ok | ok | ok |

The host's route to the container was correct in both failing cases, so skipping /24s that overlap a host route would not have helped. The result fits Tailscale's netfilter rule that drops the whole /10 on other interfaces, but the rules themselves were not dumped.

- **A /24 that overlaps another network of the runtime, or the subnet of a host interface address, is skipped.** The interface check is best effort: if the interfaces can't be read, groundfog carries on without it. In a container or on a VM runtime, groundfog doesn't see the runtime host's interfaces, and we accept that.
- **When no /24 is left, creating the network fails.** The error names the range, any interface in the way and `groundfog prune`. An overlapping /24 is never taken anyway.
- **Each network on the Overflow range logs a warning**, since the usual cause is networks that `groundfog prune` would remove.
- **A VPC container network never uses it.** When its Declared range overlaps another network and the pools are used up, it goes straight to a Fallback range in `10.240.0.0/12`.

## Considered options

- **Keep `100.64.0.0/10` as a last resort.** The silent failure would come back on Tailscale hosts.
- **Use `10.240.0.0/12`.** VPC Fallback ranges already use it.
- **A flag or config option for the range.** Not needed once the default works.
- **Only warn about Tailscale.** The network would still be unreachable.

## Consequences

- ADR 0056 rejected choosing subnets that avoid the host's addresses, partly because groundfog would then allocate subnets itself. For the Overflow range it already does, so that objection doesn't apply here. The other one, that an adapter which appears later can still collide, does apply, and we accept it.
- `198.18.0.0/15` is reserved for benchmarking, so a lab network that really uses it can clash. The interface check catches that only where the host has an interface in it.
- A Persistent Instance's networks outlive an upgrade, so some stay in `100.64.0.0/10`. Nothing recreates them, because stored VPC and Cloud SQL state can refer to the old subnet. `groundfog doctor` warns about each one when the host also has an address of its own in that range.
