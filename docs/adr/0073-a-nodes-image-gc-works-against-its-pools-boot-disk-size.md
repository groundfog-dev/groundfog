# A node's image GC works against its node pool's boot disk size

A GKE node's kubelet collects images at 85% of the image filesystem it sees. On GKE that is the node's boot disk. A node container's `/var/lib/rancher/k3s` is a volume on the Runtime disk, which under Docker Desktop is as big as the host's disk, so the kubelet's GC fired only once the host was already full. One machine's five node volumes held 42 GB, mostly old image tags, and the host ran out of space (#1052).

So the emulator runs image GC itself, against the node pool's boot disk: `diskSizeGb` (100 GB by default, as on GKE, counted in GiB as Compute Engine does). When a node's image storage reaches the pool's `kubeletConfig.imageGcHighThresholdPercent` (85 by default) of that size, unused images are removed, oldest-used first, until it is under `imageGcLowThresholdPercent` (80 by default). This follows the kubelet's own algorithm. The emulator records when it first saw each image and when it last saw a container use it, on the Emulator clock and in memory, so after a restart every image counts as just seen. Images are ranked by last use, then by first sight. An image first seen less than `imageMinimumGcAge` ago (2 minutes by default) is kept, so an image pulled for a container about to start survives.

A node's image storage is what containerd's snapshots use (the CRI's `imagefsinfo`, which the kubelet reads), plus the image content containerd keeps alongside (the sum of image sizes). The kubelet counts only the snapshots. On the emulator, the content takes space on the same disk, so it is counted too. The CRI does not report an image's snapshots on their own. So a removal is credited with the image's share of all image storage: its content size scaled by the ratio of image storage to content.

These images are never removed: one any container on the node was created from, running or exited, by ID, tag or digest; a pinned one; and a system image nodes import at start (the version's preload list). A private node has no route to pull a system image again.

The emulator reaches a node's images by running `crictl` in the node container. GC runs on each running cluster's nodes once a minute of real time, and from `gcpemu time advance`. In a Deterministic Instance it runs only when the clock is advanced, as the Registry cleanup pass does (ADR 0070). The kubelet's own GC is left on.

## The free-space floor

Each node's boot disk caps only that node. A pool's nodes all keep their volumes on the one Runtime disk, each with its own copy of the same images, so five nodes at the 100 GB default may hold 425 GB before any of them collects. One laptop's five nodes held 89 GB of Docker Desktop's 123 GB, the host went down to 116 MiB free, and every node exited (#1227).

So GC also has a floor of free space on the Runtime disk: the Instance setting `gkeImageGcFreeSpace` (`--gke-image-gc-free-space`, `GCPEMU_GKE_IMAGE_GC_FREE_SPACE`), a size such as `10GiB` or a byte count, 10 GiB by default, with `0` turning it off. A value that is not a size stops `gcpemu start`. After the boot-disk passes, the emulator reads the Runtime disk's free space with `df` over the k3s data directory in a node. Every node's volume is on that disk, so one node's reading stands for all of them. When it is under the floor, the unused images of every node of every running cluster in the Instance are ranked together, by last use and then first sight, as each node's GC ranks its own. A copy of an image on each of two nodes is two entries, each ranked by its own node's use. They are removed in that order, free space being read again after each, until it is the floor plus 5 GiB, so GC does not hover at the floor. The images boot-disk GC never removes, including ones younger than the pool's `imageMinimumGcAge`, are kept here too.

A pass that ends still under the floor logs one warning, naming the free space, the floor and each node's image storage, and logs it again only after a pass has found free space back at or above the floor. An Instance's floor touches only its own nodes: two Instances on one Runtime disk each run their own. The floor runs with boot-disk GC: once a minute after a cluster's pass, and on a clock advance after every cluster's, so in a Deterministic Instance only then.

### The Backing volume

On a VM runtime the Runtime disk is a file on the host, on the Backing volume, and `df` in a node reads only the Runtime disk. Under Docker Desktop on macOS, `Docker.raw` is a sparse file as big as the host's disk, and space freed in the VM goes back to the host only later. On one laptop the host was down to 487 MiB free while the VM showed about 100 GiB free. The floor never fired, every Managed container exited 255 together, and the warning never fired either (#1376). Pruning afterwards cut node volumes from 72 GiB to 43 GiB, so the floor would have had plenty to remove.

So the floor reads the Backing volume too. The emulator finds it once, at the first floor pass. The Instance setting `gkeImageGcBackingPath` (`--gke-image-gc-backing-path`, `GCPEMU_GKE_IMAGE_GC_BACKING_PATH`) names any path on it and comes first; a path that does not exist stops `gcpemu start`. Otherwise the runtime that the Engine API's `/info` identifies decides where to look:

- **Docker Desktop:** `DataFolder` in `settings-store.json`, else the OS's default disk directory (`~/Library/Containers/com.docker.docker/Data/vms/0/data` on macOS, `~/.docker/desktop/vms/0/data` on Linux, and on Windows `%LOCALAPPDATA%\Docker\wsl\disk`, `%ProgramData%\DockerDesktop\vm-data` or `%LOCALAPPDATA%\Docker\vm-data`).
- **Podman machine:** `ImagePath.Path` in the machine's config under `~/.config/containers/podman/machine/<provider>/`, the default machine's first. `podman machine inspect` doesn't show it.
- **Colima:** `$LIMA_HOME`, else `_lima` in Colima's home (`$COLIMA_HOME`, else `~/.colima`).
- **Rancher Desktop:** `~/Library/Application Support/rancher-desktop/lima`.
- **OrbStack:** `~/Library/Group Containers/HUAQ24HBR6.dev.orbstack/data`.

On macOS, `/info` from Colima and Rancher Desktop names only the VM's Linux distribution, so the emulator tells them apart by the active endpoint: `DOCKER_HOST`, else the current Docker context's (`DOCKER_CONTEXT`, else `currentContext` in `config.json` under `$DOCKER_CONFIG` or `~/.docker`). A socket under `~/.colima/` (or `$COLIMA_HOME`) is Colima's, and `~/.rd/docker.sock` is Rancher Desktop's. With neither set, or the `default` context, detection takes the socket list, so a docker runtime that isn't Docker Desktop or OrbStack is taken for Colima. Any other endpoint, such as a remote host reached over TCP or SSH, has no Backing volume on this host (#1399).

A place counts only if it exists; the emulator never searches for disk images. When none does, the floor reads only the Runtime disk, as before, and logs one info line naming the runtime. Docker Engine and Podman on Linux run containers on the host, so they have no Backing volume. Nor has a Containerized Instance, which can't see the host's file systems: it logs one info line saying so.

At the start of a pass the emulator reads the Backing volume's free space on the host (`statfs`, or `GetDiskFreeSpaceEx` on Windows), alongside the Runtime disk's. When the Backing volume is short of the floor plus 5 GiB by *d*, images go until the Runtime disk's free space has risen by *d*, or has reached the floor plus 5 GiB, whichever is more. Ranking and the images kept are as above. Only the Runtime disk is read again after each removal: the Backing volume shows freed space late, and read again it would have every unused image removed. A pass that removed images then runs `fstrim` on the k3s data directory in one node, so the runtime can give the space back; a failed trim is only logged at debug level.

What a pass freed on the Runtime disk is credited to the Backing volume until it shows up there. Later passes count the credit as free on the Backing volume. It shrinks as the Backing volume's free space rises, and expires 10 minutes after the pass that freed it. Without it, a runtime that never gives space back, such as a Podman machine on QEMU, would lose its whole image cache within minutes, one pass a minute.

The warning names the short disk, the Runtime disk or the Backing volume, and gives both free figures. When the Backing volume is short, it adds that other files on the host count too, and that capping the runtime's disk size keeps the VM filling before the host does. When a credit expired with the Backing volume still short, it also says the runtime is not giving freed space back.

## The kubelet's eviction thresholds

The kubelet also evicts pods when its file systems run short, and those are on the Runtime disk too. k3s set `nodefs.available` and `imagefs.available` to 5% and the minimum reclaim to 10%, Autopilot nodes kept the 5%, and Standard nodes ran k3s's defaults. On one host's 913 GiB Runtime disk a node went into DiskPressure under about 46 GiB free, far above the 10 GiB floor, so the kubelet evicted pods before the floor removed any image. The 10% minimum reclaim then held DiskPressure until 15% was free, about 137 GiB. The node evicted every pod it could, and a StatefulSet pod whose `local-path` PersistentVolume was pinned to it stayed Pending for about 7 hours (#1379).

Only the oldest of the cluster's four nodes went into pressure, though all of them measured the same disk and reported the same figures. The disk crossed 95% only briefly. The oldest node's 10-second eviction check fell inside that dip and the others' checks fell outside it, and the minimum reclaim then kept the oldest node in pressure while free space stayed between 5% and 15%. It needs no fix of its own.

So every node's kubelet, Standard and Autopilot, now evicts at sizes tied to the floor: `nodefs.available` and `imagefs.available` below half of `gkeImageGcFreeSpace` (5 GiB with the 10 GiB default, and 5 GiB when the floor is `0`), with a minimum reclaim of 1 GiB for each, and `memory.available` below 100 MiB, as on GKE. The floor removes images until the floor plus 5 GiB is free, so it always acts first, and the kubelet evicts only when the floor has nothing left to remove. The sizes are exact quantities, never percentages, so a node's thresholds don't depend on how big the Runtime disk is.

The flags are on the k3s agent command line that the emulator builds for the node, so they are in the node container's command. A node keeps the thresholds it was created with, including one created by an older emulator with none, and a node survives an emulator restart unchanged. A changed floor reaches a node only when the node is next recreated. `gcpemu doctor` warns about each node whose flags differ from what the current floor gives.

## Considered options

- **Set the kubelet's thresholds from the pool.** The kubelet measures the Runtime disk, so the thresholds would still be percentages of that whole disk.
- **Give each node a filesystem of `diskSizeGb`.** A loop device or a size-limited volume needs runtime support that Docker Desktop and Podman lack. A full node would also fail writes instead of collecting images.
- **Measure with `du` over containerd's directories.** Exact, but it walks every file of every image each minute on every node.
- **`crictl rmi --prune`.** Removes every unused image at once, including the ones the next deploy is about to use again.
- **One image store shared by every node.** An image would be stored once rather than once per node. Each k3s node runs its own containerd, and containerd locks its metadata database to one daemon, so nodes cannot share its content store. The registry's pull-through cache already saves pulling an image again, but every node still unpacks its own copy.
- **A floor as a percentage of the Runtime disk,** as the kubelet's `imagefs.available` eviction signal is. On a large disk mostly full of other files, a percentage is breached by files GC cannot remove, so it would remove every unused image on every pass while freeing little.
- **Free each node's share of the shortfall.** It removes images still in use elsewhere before older ones, where the issue asks for the oldest-used first across every node.
- **Free space as the smaller of both disks, read again after each removal.** The Backing volume shows freed space late, so every unused image would go before its reading rose.
- **GKE's eviction thresholds, as percentages of the pool's `diskSizeGb`:** 10% for `nodefs.available` and 15% for `imagefs.available`. At the 100 GB default that is 10 and 15 GiB of free space, at or above the 10 GiB floor, so the kubelet would still evict before the floor frees images.
- **Fixed eviction sizes not tied to the floor.** They would drift from the floor whenever it is changed, and a floor set below them would let the kubelet evict first again.
- **Search the host for disk images.** Slow, and it can find stale images of runtimes no longer in use.
- **Mount the host's file systems into a Containerized Instance.** It widens what the container sees for one reading.

## Consequences

- A node that held more than its boot disk's high threshold before this change shrinks on the first pass.
- An image last used before a restart may be removed before one that was never used. Each is first seen when the emulator starts, as with a kubelet restart.
- Freed space is estimated, so a pass can remove one image more or fewer than needed. Snapshot usage includes containers' writable layers, which removing images cannot free. A node held over the threshold by those keeps losing its unused images, one pass at a time. The kubelet does the same.
- In a Deterministic Instance, the minimum age counts on the Emulator clock from the first pass that saw an image. Two clock advances longer than it can remove an image that was pulled for a container not yet created.
- The floor removes only images. Node volumes, local-path PersistentVolumes, Cloud SQL data and its WAL archive, and other Managed containers' data take space on the same disk, and when they hold it under the floor, the warning says so.
- In a Deterministic Instance, free space is read from the real disk, not the Emulator clock, so the Runtime disk can fill between clock advances.
- The floor can remove a node's images while that node's boot disk is far from its high threshold, which GKE's kubelet would not do.
- A host kept under the floor by other files costs up to one shortfall's worth of unused images every 10 minutes, as each credit expires.
- The credit is held only in the emulator's memory, one per Instance. Restarting the emulator forgets it, so the next pass may remove another shortfall's worth, and two Instances on one Backing volume each make up the whole shortfall.
- A node keeps the eviction thresholds it was created with until it is recreated: a node from before #1379 keeps 5% of the Runtime disk, and a changed floor doesn't reach running nodes. Nothing recreates them on its own; `gcpemu doctor` lists them. Upgrading a Standard pool, even to the version it runs, recreates its nodes; an Autopilot cluster's last node is never removed, so a one-node Autopilot cluster has to be created again.
- The kubelet's own image GC, at 85% of the whole Runtime disk, is still on, as above.
- A runtime that moves its disk, or one not in the list, falls back to reading only the Runtime disk until `gkeImageGcBackingPath` is given.
