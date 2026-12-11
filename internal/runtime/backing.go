package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
)

// The Backing volume (#1376): the host file system that holds a VM
// runtime's Runtime disk as a file, such as Docker Desktop's Docker.raw.
// The file grows as the VM writes and gives space back only later, so the
// host can fill while the Runtime disk shows plenty free. GKE node image
// GC's free-space floor reads it too, from the host.

// BackingHost is what the Backing volume lookup reads from the host; tests
// fake it.
type BackingHost struct {
	GOOS   string
	Home   string
	Getenv func(string) string
}

// HostBacking is the emulator's own host.
func HostBacking() BackingHost {
	home, _ := os.UserHomeDir()
	return BackingHost{GOOS: goruntime.GOOS, Home: home, Getenv: os.Getenv}
}

// Backing is a runtime's Backing volume: the runtime, as logs name it, and
// a path on the volume. Runtime is "" when the runtime runs containers on
// the host itself, which has no Backing volume; Path is "" when none of
// the runtime's known places exists.
type Backing struct {
	Runtime string
	Path    string
}

// BackingVolume finds the Backing volume of the runtime info describes,
// reached at the Runtime endpoint endpoint, on h, by the runtime's known
// places only: it never searches for disk images.
func BackingVolume(info Info, endpoint string, h BackingHost) Backing {
	var b Backing
	var cands []string
	osName, kernel := strings.ToLower(info.OS), strings.ToLower(info.Kernel)
	switch {
	case strings.Contains(osName, "docker desktop"), strings.Contains(kernel, "linuxkit"):
		b.Runtime, cands = "Docker Desktop", h.dockerDesktop()
	case strings.Contains(osName, "orbstack"), strings.Contains(kernel, "orbstack"):
		b.Runtime = "OrbStack"
		cands = []string{filepath.Join(h.Home, "Library", "Group Containers", "HUAQ24HBR6.dev.orbstack", "data")}
	case info.Name == "podman" && h.GOOS != "linux":
		b.Runtime, cands = "Podman machine", h.podmanMachine()
	case info.Name == "docker" && h.GOOS == "darwin":
		// /info names only the VM's distribution for the runtimes left on
		// macOS, so the socket the emulator connected to, followed through
		// links such as /var/run/docker.sock, says which it is. A remote
		// host's volume is not on this one, and an unknown socket has none
		// until gkeImageGcBackingPath is set (#1399).
		sock, ok := strings.CutPrefix(endpoint, "unix://")
		if !ok || !filepath.IsAbs(sock) {
			return Backing{}
		}
		sock = resolve(sock)
		switch {
		case within(resolve(h.colimaHome()), sock):
			b.Runtime = "Colima"
			if d := h.Getenv("LIMA_HOME"); d != "" {
				cands = []string{d}
			} else {
				cands = []string{filepath.Join(h.colimaHome(), "_lima")}
			}
		case sock == resolve(filepath.Join(h.Home, ".rd", "docker.sock")):
			b.Runtime = "Rancher Desktop"
			cands = []string{filepath.Join(h.Home, "Library", "Application Support", "rancher-desktop", "lima")}
		default:
			return Backing{}
		}
	default:
		return Backing{}
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			b.Path = c
			break
		}
	}
	return b
}

// colimaHome is Colima's home: $COLIMA_HOME, else ~/.colima.
func (h BackingHost) colimaHome() string {
	if d := h.Getenv("COLIMA_HOME"); d != "" {
		return d
	}
	return filepath.Join(h.Home, ".colima")
}

// resolve is path p with its links followed, or p cleaned when they
// can't be.
func resolve(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// within reports whether p is under the directory dir.
func within(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// dockerDesktop lists Docker Desktop's disk directories: settings-store's
// DataFolder, then the OS's defaults.
func (h BackingHost) dockerDesktop() []string {
	var store string
	switch h.GOOS {
	case "darwin":
		store = filepath.Join(h.Home, "Library", "Group Containers", "group.com.docker", "settings-store.json")
	case "windows":
		if d := h.Getenv("APPDATA"); d != "" {
			store = filepath.Join(d, "Docker", "settings-store.json")
		}
	default:
		store = filepath.Join(h.Home, ".docker", "desktop", "settings-store.json")
	}
	var cands []string
	if b, err := os.ReadFile(store); store != "" && err == nil {
		var s struct{ DataFolder string }
		if json.Unmarshal(b, &s) == nil && s.DataFolder != "" {
			cands = append(cands, s.DataFolder)
		}
	}
	switch h.GOOS {
	case "darwin":
		cands = append(cands, filepath.Join(h.Home, "Library", "Containers", "com.docker.docker", "Data", "vms", "0", "data"))
	case "windows":
		local := h.Getenv("LOCALAPPDATA")
		if local != "" {
			cands = append(cands, filepath.Join(local, "Docker", "wsl", "disk"))
		}
		if d := h.Getenv("ProgramData"); d != "" {
			cands = append(cands, filepath.Join(d, "DockerDesktop", "vm-data"))
		}
		if local != "" {
			cands = append(cands, filepath.Join(local, "Docker", "vm-data"))
		}
	default:
		cands = append(cands, filepath.Join(h.Home, ".docker", "desktop", "vms", "0", "data"))
	}
	return cands
}

// podmanMachine lists the disk images of Podman machines, from their
// configs' ImagePath, the default machine's first.
func (h BackingHost) podmanMachine() []string {
	cfg := h.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(h.Home, ".config")
	}
	files, _ := filepath.Glob(filepath.Join(cfg, "containers", "podman", "machine", "*", "*.json"))
	slices.SortStableFunc(files, func(a, b string) int {
		da := strings.TrimSuffix(filepath.Base(a), ".json") == "podman-machine-default"
		db := strings.TrimSuffix(filepath.Base(b), ".json") == "podman-machine-default"
		switch {
		case da && !db:
			return -1
		case db && !da:
			return 1
		}
		return 0
	})
	var cands []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var m struct {
			ImagePath struct{ Path string }
		}
		if json.Unmarshal(b, &m) == nil && m.ImagePath.Path != "" {
			cands = append(cands, m.ImagePath.Path)
		}
	}
	return cands
}
