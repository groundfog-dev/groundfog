# GKE pods run under containerd's AppArmor profile, which the node loads precompiled

On a host that enforces AppArmor, GKE pods ran unconfined, so the host's own per-program profiles attached inside them: with Ubuntu's `qpdf` profile loaded, `qpdf` in a pod could not open its file, and a pod asking for the `RuntimeDefault` profile never started (#1525). On GKE, containers run under containerd's default profile, `cri-containerd.apparmor.d`. containerd leaves AppArmor off in a node because securityfs isn't mounted there and `rancher/k3s` has no `apparmor_parser`. We decided that a node on such a host confines its pods with that profile, which the node's Sidecar agent loads into the host's kernel from a compiled copy embedded in the `groundfog` binary.

- **The profile is loaded without a parser.** The agent writes the compiled profile through securityfs and puts a placeholder at `/sbin/apparmor_parser`. containerd checks that this file exists, but runs it only when the profile isn't loaded.
- **It is loaded when missing, reused when present, and never unloaded.** The host has one kernel, so the profile is shared by every cluster and Instance and by any containerd on the host. Unloading it could strip confinement from another Instance's pods. Docker leaves `docker-default` loaded in the same way.
- **k3s runs under the host's `runc` profile where Ubuntu's restriction is on.** With `kernel.apparmor_restrict_unprivileged_unconfined=1`, a pod started from an unconfined k3s gets the stacked label `cri-containerd.apparmor.d//&unconfined`. Host profiles still attach under it, and signals between a pod's own processes are denied. Starting k3s under a named unconfined profile avoids this. Ubuntu's `apparmor` package ships one named `runc`, and containerd's profile already accepts signals from that name.
- **It is compiled for AppArmor ABI 3.0**, the one containerd's template pins. A copy compiled for kernel 5.4's features denied pods all networking. The source is containerd's template without the optional `abstractions/base`, which is GPL-2. The source and the compiled copy are committed, and CI checks that compiling one gives the other.
- **A node that can't set this up starts as before**, with its pods unconfined and a warning in its log. The agent then leaves securityfs unmounted, because with it mounted the kubelet accepts AppArmor pods that containerd refuses.
- **There is no setting to turn it off.** A pod opts out as on GKE, with `appArmorProfile: {type: Unconfined}`.

## Considered options

- **Ship a real `apparmor_parser`** in the node. It is closest to a real node, and compiles for the kernel it runs on. But it is a GPL binary to build for two architectures, keep updated and cover in the Third-party notices (ADR 0105), to load one profile that rarely changes.
- **Only mount securityfs.** containerd still finds no parser, so a `RuntimeDefault` pod still fails to start.
- **Load a named unconfined profile of our own for k3s.** It would be a second profile in the host's kernel, and a `cri-containerd.apparmor.d` that the host's containerd loaded would not accept signals from its name, so pods might not stop.
- **Replace a profile that is already loaded.** It would change the confinement of containers groundfog doesn't own.
- **Fail the node when setup fails.** Clusters that start today would stop starting.

## Consequences

- Some pods that worked now fail, such as one that calls `mount` with only `CAP_SYS_ADMIN`.
- Privileged pods and `Unconfined` pods are not confined, so the host's per-program profiles still attach in them. Where k3s runs under `runc`, their label is `runc (unconfined)`, not `unconfined`.
- A running node keeps its pods unconfined until its container is next recreated.
- The profile stays in the host's kernel until it reboots, after every Instance is gone.
- containerd ignores AppArmor when the `container` environment variable is set, as Podman sets it, so the agent drops it before starting k3s.
- The Build daemon is not covered: its image has no `apparmor_parser` either, and it needs its own check.
