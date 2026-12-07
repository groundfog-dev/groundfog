package gke

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/linuxuser586/gcpemu/internal/clock"
	"github.com/linuxuser586/gcpemu/internal/runtime"
)

// backingNode is one node on disk with n unused 2 GiB images, i0 to i{n-1},
// first seen at T0, so a floor pass ranks them by name.
func backingNode(t *testing.T, disk *fakeDisk, n int) ([]floorNode, *fakeImageStore) {
	t.Helper()
	st := &fakeImageStore{disk: disk}
	for i := range n {
		st.imgs = append(st.imgs, criImage{ID: fmt.Sprintf("i%d", i), Size: 2 * gib})
	}
	g := &imageGC{}
	observe(t, g, st, nil, gcT0)
	return []floorNode{{cluster: "c", node: "n", st: st, gc: g, minAge: 2 * time.Minute}}, st
}

// With the Runtime disk well above the floor and the Backing volume short
// by d, a floor pass removes the oldest-used images until the Runtime
// disk's free space has risen by d, and stops there, though the Backing
// volume has not yet shown any of it (#1376). It then trims the node's
// data directory so the runtime can give the space back.
func TestImageGCFloorBackingVolumeShortfall(t *testing.T) {
	disk := &fakeDisk{free: 50 * gib}
	nodes, st := backingNode(t, disk, 10)
	credit := &backingCredit{}
	res, err := floorPass(context.Background(), nodes, 10*gib, &backingReading{free: 8 * gib, credit: credit}, gcT0.Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// Short by 10 + 5 - 8 = 7 GiB: from 50 GiB, 2 GiB a removal, four
	// removals reach 58 GiB, the first at or past 57.
	if want := []string{"i0", "i1", "i2", "i3"}; !slices.Equal(st.removed, want) {
		t.Errorf("removed %v, want %v", st.removed, want)
	}
	if res.free != 58*gib || res.backingFree != 8*gib || res.breached || res.runtimeShort || res.backingShort {
		t.Errorf("result %+v; want Runtime disk 58 GiB, Backing volume 8 GiB, neither short", res)
	}
	if st.trims != 1 {
		t.Errorf("%d trims after removing images, want 1", st.trims)
	}
}

// The space a pass freed is credited to the Backing volume until it shows
// up there: a second pass within 10 minutes, with the Backing volume's
// free space unchanged, removes nothing; once the credit has expired, a
// pass removes one more shortfall's worth and reports that the runtime is
// not giving space back.
func TestImageGCFloorBackingVolumeCreditExpires(t *testing.T) {
	disk := &fakeDisk{free: 50 * gib}
	nodes, st := backingNode(t, disk, 10)
	credit := &backingCredit{}
	pass := func(at time.Duration) floorResult {
		t.Helper()
		res, err := floorPass(context.Background(), nodes, 10*gib, &backingReading{free: 8 * gib, credit: credit}, gcT0.Add(at))
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	pass(10 * time.Minute)
	st.removed = nil
	if res := pass(15 * time.Minute); len(st.removed) > 0 || res.breached {
		t.Errorf("second pass within 10 minutes removed %v (breached %v), want nothing", st.removed, res.breached)
	}
	if st.trims != 1 {
		t.Errorf("%d trims, want 1: a pass that removed nothing trims nothing", st.trims)
	}
	res := pass(20 * time.Minute)
	if want := []string{"i4", "i5", "i6", "i7"}; !slices.Equal(st.removed, want) {
		t.Errorf("after the credit expired removed %v, want %v", st.removed, want)
	}
	if !res.notReturning {
		t.Error("a credit expired with the Backing volume still short, but the result does not say the runtime is not giving space back")
	}
}

// The credit shrinks as the Backing volume's free space rises: what rose
// is no longer owed, so a later fall below the floor is short by more.
func TestImageGCFloorBackingVolumeCreditShrinks(t *testing.T) {
	disk := &fakeDisk{free: 50 * gib}
	nodes, st := backingNode(t, disk, 10)
	credit := &backingCredit{}
	pass := func(backing int64, at time.Duration) {
		t.Helper()
		if _, err := floorPass(context.Background(), nodes, 10*gib, &backingReading{free: backing, credit: credit}, gcT0.Add(at)); err != nil {
			t.Fatal(err)
		}
	}
	pass(8*gib, 10*time.Minute) // frees 8 GiB, credited
	st.removed = nil
	pass(12*gib, 11*time.Minute) // 4 GiB of it showed up: 4 GiB credit left
	if len(st.removed) > 0 {
		t.Fatalf("removed %v with the Backing volume at 12 GiB", st.removed)
	}
	// Other files take the Backing volume to 5 GiB: 5 + 4 is 9 GiB, short
	// by 15 - 9 = 6 GiB, three images. With the whole 8 GiB still
	// credited, it would not be short at all.
	pass(5*gib, 12*time.Minute)
	if want := []string{"i4", "i5", "i6"}; !slices.Equal(st.removed, want) {
		t.Errorf("removed %v, want %v", st.removed, want)
	}
}

// Without a Backing volume, a pass that removes images trims nothing.
func TestImageGCFloorNoBackingVolumeDoesNotTrim(t *testing.T) {
	nodes, st := backingNode(t, &fakeDisk{free: 8 * gib}, 10)
	if _, err := floorPass(context.Background(), nodes, 10*gib, nil, gcT0.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(st.removed) == 0 || st.trims != 0 {
		t.Errorf("removed %v, %d trims; want removals and no trim", st.removed, st.trims)
	}
}

// A trim that fails is reported as the pass's error, which is only logged:
// the removals stand and the pass's reading is still known.
func TestImageGCFloorTrimFailureKeepsThePass(t *testing.T) {
	nodes, st := backingNode(t, &fakeDisk{free: 50 * gib}, 10)
	st.failTrim = true
	res, err := floorPass(context.Background(), nodes, 10*gib, &backingReading{free: 8 * gib, credit: &backingCredit{}}, gcT0.Add(10*time.Minute))
	if err == nil {
		t.Error("a failed trim is not reported")
	}
	if !res.measured || len(res.removed) != 4 || res.breached {
		t.Errorf("result %+v; want 4 removals, measured, not breached", res)
	}
}

// backingService is a Deterministic Service with one running cluster whose
// node has n unused 2 GiB images on a Runtime disk with runtimeFree, and
// whose Backing volume, at gkeImageGcBackingPath, has *backingFree. It
// returns the node's store, the logs and how many times the Backing
// volume was read.
func backingService(t *testing.T, n int, runtimeFree int64, backingFree *int64) (*Service, *fakeImageStore, *bytes.Buffer, *int) {
	t.Helper()
	s := newDeterministicService(t)
	var logs bytes.Buffer
	s.env.Log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s.env.Config.Containerized = "false"
	path := t.TempDir()
	s.env.Config.GKEImageGCBackingPath = path
	reads := new(int)
	s.testHostFree = func(p string) (int64, error) {
		if p != path {
			t.Errorf("read the Backing volume at %q, want %q", p, path)
		}
		*reads++
		return *backingFree, nil
	}
	st := &fakeImageStore{disk: &fakeDisk{free: runtimeFree}}
	for i := range n {
		st.imgs = append(st.imgs, criImage{ID: fmt.Sprintf("i%d", i), Size: 2 * gib})
	}
	floorCluster(t, s, "c", "n")
	s.testImageStore = func(string, string) nodeImageStore { return st }
	return s, st, &logs, reads
}

// advanceFloor advances s's Emulator clock by d, which runs image GC and
// its free-space floor.
func advanceFloor(t *testing.T, s *Service, d time.Duration) {
	t.Helper()
	s.env.Clock.(*clock.Offset).Advance(d)
	if err := s.ClockAdvanced(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// With the setting naming a path on the Backing volume, the floor reads
// it on each pass. A pass that ends with the Backing volume still short
// warns once, naming the Backing volume and both disks' free space, and
// saying what else uses the host and how to cap the Runtime disk. Once a
// credit expired with it still short, the next warning says the runtime is
// not giving freed space back.
func TestImageGCFloorBackingVolumeWarning(t *testing.T) {
	backing := 8 * gib
	s, st, logs, reads := backingService(t, 4, 50*gib, &backing)
	warnings := func() []string {
		var w []string
		for l := range strings.SplitSeq(logs.String(), "\n") {
			if strings.Contains(l, "level=WARN") {
				w = append(w, l)
			}
		}
		return w
	}

	advanceFloor(t, s, 0) // every image just seen: none can go
	w := warnings()
	if len(w) != 1 {
		t.Fatalf("%d warnings with the Backing volume short and nothing removable, want 1:\n%s", len(w), logs)
	}
	for _, want := range []string{"the Backing volume is still below", "free=53687091200", "backingFree=8589934592", "floor=10737418240", "other files on the host", "cap"} {
		if !strings.Contains(w[0], want) {
			t.Errorf("warning does not say %q: %s", want, w[0])
		}
	}
	if strings.Contains(w[0], "giving") {
		t.Errorf("first warning says the runtime is not giving space back: %s", w[0])
	}
	if *reads != 1 {
		t.Errorf("Backing volume read %d times in one pass, want 1", *reads)
	}

	advanceFloor(t, s, 5*time.Minute) // all four go; 8 GiB credited
	if len(st.removed) != 4 || st.trims != 1 {
		t.Fatalf("removed %v, %d trims; want all four, one trim", st.removed, st.trims)
	}
	advanceFloor(t, s, 11*time.Minute) // the credit expired; still 8 GiB
	w = warnings()
	if len(w) != 2 || !strings.Contains(w[1], "not giving freed space back") {
		t.Errorf("after the credit expired with the Backing volume short, warnings:\n%s", strings.Join(w, "\n"))
	}
}

// The setting comes before the runtime's own Backing volume: the runtime
// is never asked, and the setting's path is the one read.
func TestImageGCFloorBackingPathSettingFirst(t *testing.T) {
	backing := 100 * gib
	s, _, _, reads := backingService(t, 1, 50*gib, &backing)
	s.testBackingLookup = func(context.Context) (runtime.Backing, error) {
		t.Error("looked the Backing volume up with the setting given")
		return runtime.Backing{Runtime: "Docker Desktop", Path: t.TempDir()}, nil
	}
	advanceFloor(t, s, 0)
	if *reads != 1 {
		t.Errorf("read the setting's Backing volume %d times, want 1", *reads)
	}
}

// Without the setting, the runtime's Backing volume is read; a VM runtime
// whose known places are all missing gets one info line naming it and the
// setting, and the floor reads only the Runtime disk.
func TestImageGCFloorBackingVolumeLookup(t *testing.T) {
	backing := 100 * gib
	s, _, logs, reads := backingService(t, 1, 50*gib, &backing)
	path := s.env.Config.GKEImageGCBackingPath
	s.env.Config.GKEImageGCBackingPath = ""
	lookups := 0
	s.testBackingLookup = func(context.Context) (runtime.Backing, error) {
		lookups++
		return runtime.Backing{Runtime: "Docker Desktop", Path: path}, nil
	}
	advanceFloor(t, s, 0)
	advanceFloor(t, s, time.Minute)
	if lookups != 1 || *reads != 2 {
		t.Errorf("%d lookups, %d reads over two passes; want 1 lookup, 2 reads", lookups, *reads)
	}

	s, _, logs, reads = backingService(t, 1, 50*gib, &backing)
	s.env.Config.GKEImageGCBackingPath = ""
	s.testBackingLookup = func(context.Context) (runtime.Backing, error) { return runtime.Backing{Runtime: "Podman machine"}, nil }
	advanceFloor(t, s, 0)
	advanceFloor(t, s, time.Minute)
	if *reads != 0 {
		t.Errorf("read a Backing volume %d times with none found", *reads)
	}
	if n := strings.Count(logs.String(), "found no Backing volume"); n != 1 || !strings.Contains(logs.String(), "runtime=\"Podman machine\"") ||
		!strings.Contains(logs.String(), "--gke-image-gc-backing-path") {
		t.Errorf("%d info lines about no Backing volume, want 1 naming the runtime and the setting:\n%s", n, logs)
	}
}

// A Runtime disk under the floor is named as the short disk.
func TestImageGCFloorWarningNamesRuntimeDisk(t *testing.T) {
	backing := 100 * gib
	s, _, logs, _ := backingService(t, 1, 8*gib, &backing)
	advanceFloor(t, s, 0)
	if !strings.Contains(logs.String(), "the Runtime disk is") || strings.Contains(logs.String(), "other files on the host") {
		t.Errorf("warning with only the Runtime disk short:\n%s", logs)
	}
}

// A Containerized Instance can't see the host's file systems: it logs so
// once and never reads a Backing volume, even with the setting given.
func TestImageGCFloorContainerizedSkipsBackingVolume(t *testing.T) {
	backing := gib
	s, _, logs, reads := backingService(t, 1, 50*gib, &backing)
	s.env.Config.Containerized = "true"
	advanceFloor(t, s, 0)
	advanceFloor(t, s, time.Minute)
	if *reads != 0 {
		t.Errorf("read the Backing volume %d times", *reads)
	}
	if n := strings.Count(logs.String(), "can't see the host"); n != 1 {
		t.Errorf("%d info lines about the host, want 1:\n%s", n, logs)
	}
}
