package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const demoDir = "docs/demo"

// runDemo re-records the README's demo (#1472): it runs docs/demo/session.sh
// under util-linux script, takes the Web console screenshots of the Instance
// the session left running, and writes docs/demo's images only when all of
// it worked.
func runDemo([]string) (err error) {
	if runtime.GOOS != "linux" {
		return errors.New("the demo is recorded on Linux, with util-linux script")
	}
	for _, tool := range []string{"script", "bash", "docker", "tofu", "kubectl", "node"} {
		if _, err := exec.LookPath(tool); err != nil {
			return err
		}
	}
	root, err := os.Getwd()
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "groundfog-demo-")
	if err != nil {
		return err
	}
	stopped := true // whether tmp holds no Instance's state
	defer func() {
		if stopped {
			os.RemoveAll(tmp)
		}
	}()
	work := filepath.Join(tmp, "work")
	if err := os.Mkdir(work, 0o755); err != nil {
		return err
	}
	module, err := os.ReadFile(filepath.Join(demoDir, "main.tf"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(work, "main.tf"), module, 0o644); err != nil {
		return err
	}

	// Ctrl-C ends the session but still stops its Instance.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, cancelTimeout := context.WithTimeout(ctx, 15*time.Minute)
	defer cancelTimeout()

	stderr := filepath.Join(tmp, "stderr")
	env := demoEnv(os.Environ(), filepath.Join(root, "bin"), tmp, stderr)
	command := func(ctx context.Context, dir, name string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir, cmd.Env = dir, env
		return cmd
	}
	groundfog := filepath.Join(root, "bin", "groundfog")
	defer func() {
		// A session that failed before `groundfog start` has nothing to stop.
		// Not ctx: the Instance is stopped after Ctrl-C too.
		if _, serr := os.Stat(filepath.Join(tmp, "state")); serr == nil {
			out, serr := command(context.Background(), work, groundfog, "stop").CombinedOutput()
			// An Instance interrupted while it starts can't be stopped until it is up.
			for range 30 {
				if serr == nil {
					break
				}
				time.Sleep(time.Second)
				out, serr = command(context.Background(), work, groundfog, "stop").CombinedOutput()
			}
			if serr != nil {
				stopped = false
				err = errors.Join(err, fmt.Errorf("groundfog stop: %w\n%s\nkept %s, which names the Instance", serr, out, tmp))
			}
		}
		if notes, _ := os.ReadFile(stderr); len(notes) > 0 {
			fmt.Printf("groundfog's stderr, not in the recording:\n%s", notes)
		}
	}()

	log, timing := filepath.Join(tmp, "log"), filepath.Join(tmp, "timing")
	session := fmt.Sprintf("stty cols %d rows %d && exec bash '%s'", demoCols, demoRows, filepath.Join(root, demoDir, "session.sh"))
	rec := command(ctx, work, "script", "--quiet", "--return", "--flush", "--log-out", log, "--log-timing", timing, "--command", session)
	rec.Stdout, rec.Stderr = os.Stdout, os.Stderr
	if err := rec.Run(); err != nil {
		return fmt.Errorf("the session failed: %w", err)
	}
	logText, err := os.ReadFile(log)
	if err != nil {
		return err
	}
	timingText, err := os.ReadFile(timing)
	if err != nil {
		return err
	}
	// The log's first line, which isn't drawn, names session.sh's path.
	_, shown, _ := strings.Cut(string(logText), "\n")
	if home, err := os.UserHomeDir(); err == nil && strings.Contains(shown, home) {
		return fmt.Errorf("the recording shows your home directory, %s", home)
	}
	svg, err := demoSVG(string(logText), string(timingText))
	if err != nil {
		return err
	}

	url, err := command(ctx, work, groundfog, "console", "--print").Output()
	if err != nil {
		return fmt.Errorf("groundfog console --print: %w", err)
	}
	shots := command(ctx, filepath.Join(root, "console"), "node", "scripts/demo-screenshot.ts", strings.TrimSpace(string(url)), "demo-project", tmp)
	shots.Stderr = os.Stderr
	if err := shots.Run(); err != nil {
		return fmt.Errorf("the console screenshots failed (pnpm exec playwright install chromium?): %w", err)
	}

	files := map[string][]byte{"session.svg": []byte(svg)}
	for _, name := range []string{"console-light.png", "console-dark.png"} {
		if files[name], err = os.ReadFile(filepath.Join(tmp, name)); err != nil {
			return err
		}
	}
	for name, data := range files {
		p := filepath.Join(demoDir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
		fmt.Printf("wrote %s (%d KiB)\n", p, len(data)/1024)
	}
	return nil
}

// demoEnv is the session's environment: environ without the settings that
// would change what groundfog and tofu do, and with an Ephemeral Instance on
// free ports, whose instance directory is in tmp.
func demoEnv(environ []string, bin, tmp, stderr string) []string {
	var env []string
	path := ""
	for _, kv := range environ {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case k == "PATH":
			path = v
		case k == "CI", k == "NO_COLOR", k == "KUBECONFIG", strings.HasPrefix(k, "GROUNDFOG_"),
			strings.HasPrefix(k, "TF_") && k != "TF_PLUGIN_CACHE_DIR":
		default:
			env = append(env, kv)
		}
	}
	return append(env,
		"PATH="+bin+string(os.PathListSeparator)+path,
		"TERM=xterm",
		"XDG_STATE_HOME="+filepath.Join(tmp, "state"),
		"KUBECONFIG="+filepath.Join(tmp, "no-kubeconfig"), // never the user's own
		"GROUNDFOG_EPHEMERAL=true",
		"GROUNDFOG_PORTS=0",
		"CHECKPOINT_DISABLE=1",
		"DEMO_STDERR="+stderr,
	)
}
