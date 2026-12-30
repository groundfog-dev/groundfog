# An Autopilot cluster never removes a Pinned node

An Autopilot cluster's nodes keep `local-path` PersistentVolume data on their node volumes, and removing a node deletes its volume. The autoscaler removed nodes without looking at PersistentVolumes: an Empty node after 30 s, and any node not Ready for three minutes, including one that had been Ready and ran pods. A StatefulSet pod whose volume was on such a node stayed Pending on the PersistentVolume's node affinity, and its data was gone (#1484). On GKE a PersistentVolumeClaim's default storage is a Persistent Disk, which outlives the node, and node auto-repair recreates a broken node. We decided that an Autopilot cluster never removes a Pinned node (CONTEXT.md), and that a Lost node that is also a Pinned node is kept as it is, not recreated.

- **A Pinned node is not an Empty node.** A PersistentVolume pins a node when its required node affinity matches only that node's hostname, in any phase. A Released `local-path` volume is deleted by the provisioner, and the node can then become Empty; a `Retain` volume keeps its data, so it keeps its node too.
- **A Lost node is removed unless it is a Pinned node.** Its node volume then holds only images, so nothing is lost and the cluster can add a node in its place. A Lost Pinned node is kept, and the autoscaler logs one warning naming the node, how long it has not been Ready and the volumes pinned to it, and saying to stop and start the Instance. A kept node blocks neither scale-down of other nodes nor scale-up for Pending pods.
- **A node that never became Ready is still removed** after three minutes, as before.
- **A pod that only a Pinned node can take does not trigger scale-up.** If one of its PersistentVolumeClaims is bound to a volume pinned to a node, a new node cannot take it, whether the Pinned node is full or gone. It gets a `NotTriggerScaleUp` event in place of a node added and removed every 30 s.

## Considered options

- **Never remove a Lost node.** A Lost node with nothing pinned to it would hold a slot of the Node limit and its share of capacity for nothing until the Instance restarts.
- **Recreate a Lost node with its volume kept**, as GKE's auto-repair does and as a rolling upgrade does here. It would hide why the node died, which the emulator keeps visible on purpose (#230), and a node lost to a runtime restart is a Disrupted container, whose remedy is stopping and starting the Instance: that already recreates nodes from their volumes.
- **Keep PersistentVolume data apart from the node volume**, so that it moves to another node like a Persistent Disk. That is the GKE behaviour, but it is a new storage design, not a fix to the autoscaler; it is tracked as its own enhancement.

## Consequences

- A cluster with a Lost Pinned node runs short of that node's capacity until the user stops and starts the Instance; Pending pods may add another node in its place, within the Node limit.
- A Pinned node is never scaled down, so a cluster whose volumes are spread over many nodes keeps them all, where GKE could pack the pods onto fewer nodes and move the disks. Deleting the PersistentVolumeClaims frees the nodes.
- The last Ready node is not scaled down, even when it is an Empty node and a kept Lost node remains. Its system pods would have nowhere to run, and would add a node that is then removed as empty, over and over.
- A Pinned node that this run of the emulator has not yet seen Ready is kept too, although it can't be told from one that never became Ready.
- The autoscaler lists PersistentVolumes and PersistentVolumeClaims each round, besides nodes and pods.
