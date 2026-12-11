package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// fakeBackingHost is a host of goos whose home directory and environment
// are under a temporary directory.
func fakeBackingHost(t *testing.T, goos string, env map[string]string) BackingHost {
	t.Helper()
	return BackingHost{GOOS: goos, Home: t.TempDir(), Getenv: func(k string) string { return env[k] }}
}

// mkdir makes the directories of path, under its own root, and returns it.
func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// jsonOf is v as JSON, so Windows paths' backslashes are escaped as the
// runtimes' own files escape them.
func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// writeFile writes content to path, making its directories.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	mkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

var (
	dockerDesktop = Info{Name: "docker", OS: "Docker Desktop", Kernel: "6.10.14-linuxkit"}
	orbStack      = Info{Name: "docker", OS: "OrbStack", Kernel: "6.12.5-orbstack"}
	colima        = Info{Name: "docker", OS: "Ubuntu 24.04 LTS", Kernel: "6.8.0-50-generic"}
	podmanMachine = Info{Name: "podman", OS: "fedora", Kernel: "6.11.3-200.fc40.aarch64"}
)

// Docker Desktop's disk is in its default directory for the OS, unless
// settings-store.json's DataFolder moved it (#1376).
func TestBackingVolumeDockerDesktop(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	if got := BackingVolume(dockerDesktop, h); got.Runtime != "Docker Desktop" || got.Path != "" {
		t.Errorf("no disk directory: %+v, want Docker Desktop with no path", got)
	}
	def := mkdir(t, filepath.Join(h.Home, "Library", "Containers", "com.docker.docker", "Data", "vms", "0", "data"))
	if got := BackingVolume(dockerDesktop, h); got.Path != def {
		t.Errorf("default directory: %q, want %q", got.Path, def)
	}
	if got := BackingVolume(Info{Name: "docker", Kernel: "6.10.14-linuxkit"}, h); got.Path != def {
		t.Errorf("linuxkit kernel: %+v, want Docker Desktop at %q", got, def)
	}
	moved := mkdir(t, filepath.Join(t.TempDir(), "elsewhere"))
	writeFile(t, filepath.Join(h.Home, "Library", "Group Containers", "group.com.docker", "settings-store.json"),
		jsonOf(t, map[string]any{"AutoStart": true, "DataFolder": moved}))
	if got := BackingVolume(dockerDesktop, h); got.Path != moved {
		t.Errorf("DataFolder: %q, want %q", got.Path, moved)
	}

	lh := fakeBackingHost(t, "linux", nil)
	ldef := mkdir(t, filepath.Join(lh.Home, ".docker", "desktop", "vms", "0", "data"))
	if got := BackingVolume(dockerDesktop, lh); got.Path != ldef {
		t.Errorf("Linux default directory: %q, want %q", got.Path, ldef)
	}

	local, data := t.TempDir(), t.TempDir()
	wh := fakeBackingHost(t, "windows", map[string]string{"LOCALAPPDATA": local, "ProgramData": data})
	wdef := mkdir(t, filepath.Join(data, "DockerDesktop", "vm-data"))
	if got := BackingVolume(dockerDesktop, wh); got.Path != wdef {
		t.Errorf("Windows Hyper-V directory: %q, want %q", got.Path, wdef)
	}
	// %APPDATA% unset: no settings-store.json path relative to the
	// working directory.
	t.Chdir(t.TempDir())
	writeFile(t, filepath.Join("Docker", "settings-store.json"), jsonOf(t, map[string]any{"DataFolder": t.TempDir()}))
	if got := BackingVolume(dockerDesktop, wh); got.Path != wdef {
		t.Errorf("Windows with %%APPDATA%% unset: %q, want %q", got.Path, wdef)
	}
	wsl := mkdir(t, filepath.Join(local, "Docker", "wsl", "disk"))
	if got := BackingVolume(dockerDesktop, wh); got.Path != wsl {
		t.Errorf("Windows WSL directory: %q, want %q, tried first", got.Path, wsl)
	}
}

// A Podman machine's disk image is its config's ImagePath, which `podman
// machine inspect` does not show.
func TestBackingVolumePodmanMachine(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	img := filepath.Join(t.TempDir(), "podman-machine-default-arm64.raw")
	writeFile(t, img, "")
	writeFile(t, filepath.Join(h.Home, ".config", "containers", "podman", "machine", "applehv", "podman-machine-default.json"),
		jsonOf(t, map[string]any{"ImagePath": map[string]string{"Path": img}, "Name": "podman-machine-default"}))
	if got := BackingVolume(podmanMachine, h); got.Runtime != "Podman machine" || got.Path != img {
		t.Errorf("%+v, want Podman machine at %q", got, img)
	}
	// Rootful Podman on Linux runs containers on the host itself.
	if got := BackingVolume(podmanMachine, fakeBackingHost(t, "linux", nil)); got != (Backing{}) {
		t.Errorf("Podman on Linux: %+v, want none", got)
	}
}

// Colima's disks are under $LIMA_HOME, else ~/.colima/_lima.
func TestBackingVolumeColima(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	lima := mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	if got := BackingVolume(colima, h); got.Runtime != "Colima" || got.Path != lima {
		t.Errorf("%+v, want Colima at %q", got, lima)
	}
	home := mkdir(t, filepath.Join(t.TempDir(), "lima"))
	h.Getenv = func(k string) string { return map[string]string{"LIMA_HOME": home}[k] }
	if got := BackingVolume(colima, h); got.Path != home {
		t.Errorf("$LIMA_HOME: %q, want %q", got.Path, home)
	}
	// A DOCKER_HOST elsewhere is not Colima, whatever ~/.colima holds.
	h.Getenv = func(k string) string { return map[string]string{"DOCKER_HOST": "tcp://build-box:2376"}[k] }
	if got := BackingVolume(colima, h); got != (Backing{}) {
		t.Errorf("remote DOCKER_HOST: %+v, want none", got)
	}
	h.Getenv = func(k string) string {
		return map[string]string{"DOCKER_HOST": "unix://" + filepath.Join(h.Home, ".colima", "default", "docker.sock")}[k]
	}
	if got := BackingVolume(colima, h); got.Path != lima {
		t.Errorf("DOCKER_HOST at Colima's socket: %q, want %q", got.Path, lima)
	}
}

// OrbStack's data is in its group container.
func TestBackingVolumeOrbStack(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	data := mkdir(t, filepath.Join(h.Home, "Library", "Group Containers", "HUAQ24HBR6.dev.orbstack", "data"))
	if got := BackingVolume(orbStack, h); got.Runtime != "OrbStack" || got.Path != data {
		t.Errorf("%+v, want OrbStack at %q", got, data)
	}
}

// Docker Engine on Linux runs containers on the host: no Backing volume.
func TestBackingVolumeHostRuntime(t *testing.T) {
	h := fakeBackingHost(t, "linux", nil)
	mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	if got := BackingVolume(Info{Name: "docker", OS: "Ubuntu 24.04 LTS"}, h); got != (Backing{}) {
		t.Errorf("%+v, want none", got)
	}
}

// writeContextMeta stores a Docker context named name with endpoint host
// in the Docker config directory dir, under the SHA-256 of its name.
func writeContextMeta(t *testing.T, dir, name, host string) {
	t.Helper()
	sum := sha256.Sum256([]byte(name))
	writeFile(t, filepath.Join(dir, "contexts", "meta", hex.EncodeToString(sum[:]), "meta.json"),
		jsonOf(t, map[string]any{"Name": name, "Endpoints": map[string]any{"docker": map[string]any{"Host": host, "SkipTLSVerify": false}}}))
}

// dockerContext stores a Docker context named name with endpoint host
// under home, and makes it current in config.json.
func dockerContext(t *testing.T, home, name, host string) {
	t.Helper()
	writeContextMeta(t, filepath.Join(home, ".docker"), name, host)
	writeFile(t, filepath.Join(home, ".docker", "config.json"), jsonOf(t, map[string]any{"currentContext": name}))
}

// The docker runtime left on macOS is Colima only when the active
// endpoint, from $DOCKER_HOST or the Docker context, is Colima's (#1399).
func TestBackingVolumeColimaByContext(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	lima := mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	dockerContext(t, h.Home, "colima", "unix://"+filepath.Join(h.Home, ".colima", "default", "docker.sock"))
	if got := BackingVolume(colima, h); got.Runtime != "Colima" || got.Path != lima {
		t.Errorf("Colima context: %+v, want Colima at %q", got, lima)
	}
}

// A remote host chosen by a Docker context has its volume elsewhere,
// whatever ~/.colima holds.
func TestBackingVolumeRemoteContext(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	dockerContext(t, h.Home, "build-box", "ssh://me@build-box")
	if got := BackingVolume(colima, h); got != (Backing{}) {
		t.Errorf("remote context: %+v, want none", got)
	}
}

// Rancher Desktop picks itself with a Docker context at ~/.rd/docker.sock;
// its Lima disks are under its Application Support directory.
func TestBackingVolumeRancherDesktop(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	// An uncleaned path names the same socket.
	dockerContext(t, h.Home, "rancher-desktop", "unix://"+h.Home+"//.rd/./docker.sock")
	if got := BackingVolume(colima, h); got.Runtime != "Rancher Desktop" || got.Path != "" {
		t.Errorf("no lima directory: %+v, want Rancher Desktop with no path", got)
	}
	lima := mkdir(t, filepath.Join(h.Home, "Library", "Application Support", "rancher-desktop", "lima"))
	if got := BackingVolume(colima, h); got.Runtime != "Rancher Desktop" || got.Path != lima {
		t.Errorf("%+v, want Rancher Desktop at %q", got, lima)
	}
}

// A Colima socket under $COLIMA_HOME is Colima's too, and its disks are
// under $COLIMA_HOME/_lima.
func TestBackingVolumeColimaHome(t *testing.T) {
	ch := t.TempDir()
	h := fakeBackingHost(t, "darwin", map[string]string{"COLIMA_HOME": ch})
	mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	lima := mkdir(t, filepath.Join(ch, "_lima"))
	dockerContext(t, h.Home, "colima", "unix://"+filepath.Join(ch, "default", "docker.sock"))
	if got := BackingVolume(colima, h); got.Runtime != "Colima" || got.Path != lima {
		t.Errorf("$COLIMA_HOME socket: %+v, want Colima at %q", got, lima)
	}
	// ~/.colima is not Colima's home when $COLIMA_HOME moved it.
	dockerContext(t, h.Home, "colima", "unix://"+filepath.Join(h.Home, ".colima", "default", "docker.sock"))
	if got := BackingVolume(colima, h); got != (Backing{}) {
		t.Errorf("~/.colima socket with $COLIMA_HOME elsewhere: %+v, want none", got)
	}
}

// With no $DOCKER_HOST and no context, or the "default" context,
// detection takes the socket list, where Colima is the docker runtime
// left on macOS.
func TestBackingVolumeNoContext(t *testing.T) {
	h := fakeBackingHost(t, "darwin", nil)
	lima := mkdir(t, filepath.Join(h.Home, ".colima", "_lima"))
	if got := BackingVolume(colima, h); got.Runtime != "Colima" || got.Path != lima {
		t.Errorf("no context: %+v, want Colima at %q", got, lima)
	}
	writeFile(t, filepath.Join(h.Home, ".docker", "config.json"), jsonOf(t, map[string]any{"currentContext": "default"}))
	if got := BackingVolume(colima, h); got.Runtime != "Colima" || got.Path != lima {
		t.Errorf("default context: %+v, want Colima at %q", got, lima)
	}
}
