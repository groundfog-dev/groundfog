package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// #1525, ADR 0110: the gke-node agent loads containerd's AppArmor profile
// from a compiled copy, since the node has no apparmor_parser. `just
// apparmor-profile` compiles the committed source into that copy, and
// `-check` (CI) fails if the committed copy is not what compiling gives.
//
// The parser is pinned: another version compiles the same source to other
// bytes. It is Ubuntu 26.04's, from Launchpad, which keeps every version
// it ever published, run in an Ubuntu 26.04 container pinned by digest.

const (
	apparmorSource   = "services/gke/apparmor/cri-containerd.apparmor.d"
	apparmorCompiled = apparmorSource + ".bin"
	apparmorImage    = "ubuntu:26.04@sha256:a8417def3fc37c2d8cf513fe69ef871d415a45a27847779fae461c5047710edd"
	apparmorVersion  = "5.0.2-0ubuntu1~26.04.1"
)

// apparmorDebs are the packages the parser needs, by name, with their
// SHA-256.
var apparmorDebs = map[string]string{
	"apparmor":     "8621170a44534ef32ab4f7e26a5cacabb2077a5a95bcb5236c0652f118032820",
	"libapparmor1": "50570ebe581bbfeead4403571b75ee275955c6bcbd1b4bf342228772549162b9",
}

// apparmorCompile is the container's script: it unpacks the packages
// and compiles /w/profile for ABI 3.0, the one containerd's template
// pins. A build for kernel 5.4's features denied pods all networking.
const apparmorCompile = `set -e
for d in /w/*.deb; do dpkg-deb -x "$d" /x; done
LD_LIBRARY_PATH=/x/usr/lib/x86_64-linux-gnu /x/usr/sbin/apparmor_parser \
  --config-file /x/etc/apparmor/parser.conf --base /x/etc/apparmor.d --kernel-features /x/etc/apparmor.d/abi/3.0 \
  -Q -K -o /w/out.bin /w/profile`

func runAppArmorProfile(args []string) error {
	fl := flag.NewFlagSet("apparmor-profile", flag.ContinueOnError)
	check := fl.Bool("check", false, "fail if "+apparmorCompiled+" is not what compiling "+apparmorSource+" gives, instead of writing it")
	if err := fl.Parse(args); err != nil {
		return err
	}
	src, err := os.ReadFile(apparmorSource)
	if err != nil {
		return fmt.Errorf("%w; run it from the repository's root", err)
	}
	dir, err := os.MkdirTemp("", "apparmor-profile")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	for name, sum := range apparmorDebs {
		if err := fetchDeb(filepath.Join(dir, name+".deb"), name, sum); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "profile"), src, 0o644); err != nil {
		return err
	}
	// The packages are amd64's; the compiled policy is the same on every
	// architecture.
	cmd := exec.Command("docker", "run", "--rm", "--platform", "linux/amd64", "-v", dir+":/w", apparmorImage, "sh", "-c", apparmorCompile)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("compiling %s: %w", apparmorSource, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "out.bin"))
	if err != nil {
		return err
	}
	if !*check {
		return os.WriteFile(apparmorCompiled, got, 0o644)
	}
	have, err := os.ReadFile(apparmorCompiled)
	if err != nil {
		return err
	}
	if !bytes.Equal(have, got) {
		return fmt.Errorf("%s is not what compiling %s gives: run `just apparmor-profile` and commit it", apparmorCompiled, apparmorSource)
	}
	fmt.Printf("%s matches %s\n", apparmorCompiled, apparmorSource)
	return nil
}

// fetchDeb downloads Ubuntu's package name, at apparmorVersion for amd64,
// to path, and checks that its SHA-256 is sum.
func fetchDeb(path, name, sum string) error {
	url := fmt.Sprintf("https://launchpad.net/ubuntu/+archive/primary/+files/%s_%s_amd64.deb", name, apparmorVersion)
	resp, err := (&http.Client{Timeout: 2 * time.Minute}).Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	if h := sha256.Sum256(b); hex.EncodeToString(h[:]) != sum {
		return fmt.Errorf("%s: SHA-256 %x, want %s", url, h, sum)
	}
	return os.WriteFile(path, b, 0o644)
}
