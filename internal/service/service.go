// Package service installs illion as a system service, so it starts on
// boot and restarts if it stops. On Linux that's a systemd unit; elsewhere
// it explains how to keep `illion start` running.
package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"text/template"
)

const (
	unitPath = "/etc/systemd/system/illion.service"
	envDir   = "/etc/illion"
	envPath  = "/etc/illion/env"
)

var unit = template.Must(template.New("unit").Parse(`[Unit]
Description=illion rarity trivia games
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User={{.User}}
WorkingDirectory={{.WorkDir}}
ExecStart={{.Exe}} start
Environment=ILLION_DATA={{.DataDir}}
# API keys (ANTHROPIC_API_KEY, REDDIT_CLIENT_SECRET, ILLION_CONTACT...) go here, one NAME=value per line.
EnvironmentFile=-{{.EnvFile}}
Restart=on-failure
RestartSec=5
# Lets illion use ports 80/443 for HTTPS without running as root.
AmbientCapabilities=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
ProtectSystem=full
PrivateTmp=true

[Install]
WantedBy=multi-user.target
`))

const envTemplate = `# Environment for the illion service: API keys and similar secrets.
# One NAME=value per line. Keep this file readable only by root (chmod 600).
#
# ILLION_CONTACT=https://your-site.example/   # who Wikimedia can contact about your traffic
# ANTHROPIC_API_KEY=...                         # for examples/rarity/claude_familiarity.py
# REDDIT_CLIENT_ID=...                          # for examples/rarity/reddit_mentions.py
# REDDIT_CLIENT_SECRET=...
`

// Install writes and starts the systemd unit. It must run as root.
func Install(out io.Writer, dataDir string) error {
	if runtime.GOOS != "linux" {
		explainOther(out)
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	if strings.Contains(exe, "go-build") || strings.Contains(exe, os.TempDir()) {
		return errors.New("this looks like `go run` - build a binary first: go build -o illion ./cmd/illion && sudo ./illion service install")
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("installing a service needs root - run: sudo %s service install", exe)
	}
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(absData, "site.xml")); err != nil {
		return errors.New("run `illion setup` in this folder first")
	}
	runAs := os.Getenv("SUDO_USER")
	if runAs == "" {
		u, err := user.Current()
		if err != nil {
			return err
		}
		runAs = u.Username
	}
	if runAs == "root" {
		fmt.Fprintln(out, "Note: the service will run as root. Running `sudo illion service install` from your own account runs it as you instead.")
	}
	// The service user must own the data folder (database, logs, certificates).
	if u, err := user.Lookup(runAs); err == nil {
		chownTree(absData, u)
	}
	var b strings.Builder
	if err := unit.Execute(&b, map[string]string{"User": runAs, "WorkDir": wd, "Exe": exe, "DataDir": absData, "EnvFile": envPath}); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath, []byte(b.String()), 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(envDir, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(envPath); errors.Is(err, os.ErrNotExist) {
		if err := os.WriteFile(envPath, []byte(envTemplate), 0o600); err != nil {
			return err
		}
	}
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "--now", "illion"}} {
		if o, err := exec.Command("systemctl", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("systemctl %s: %v %s", strings.Join(args, " "), err, o)
		}
	}
	fmt.Fprintf(out, "✓ illion is running as a service (user %s) and starts on boot.\n", runAs)
	fmt.Fprintf(out, "  Logs:      journalctl -u illion -f   (and %s)\n", filepath.Join(absData, "illion.log"))
	fmt.Fprintf(out, "  API keys:  sudo nano %s   then: sudo systemctl restart illion\n", envPath)
	fmt.Fprintln(out, "  After updating illion: sudo systemctl restart illion")
	return nil
}

// Uninstall stops and removes the unit (data and env file are kept).
func Uninstall(out io.Writer) error {
	if runtime.GOOS != "linux" {
		explainOther(out)
		return nil
	}
	if os.Geteuid() != 0 {
		return errors.New("removing the service needs root - run it with sudo")
	}
	exec.Command("systemctl", "disable", "--now", "illion").Run()
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	exec.Command("systemctl", "daemon-reload").Run()
	fmt.Fprintf(out, "Service removed. Your games, data and %s are untouched.\n", envPath)
	return nil
}

// Status shows systemd's view of the service.
func Status(out io.Writer) error {
	if runtime.GOOS != "linux" {
		explainOther(out)
		return nil
	}
	cmd := exec.Command("systemctl", "status", "--no-pager", "illion")
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Run() // non-zero when stopped; the output says why
	return nil
}

func explainOther(out io.Writer) {
	fmt.Fprintln(out, "Automatic service install is for Linux servers (systemd).")
	switch runtime.GOOS {
	case "windows":
		fmt.Fprintln(out, "On Windows, keep `illion start` running in a terminal, or add it to Task Scheduler")
		fmt.Fprintln(out, "(trigger: At startup; action: illion.exe start; start in: this folder).")
	case "darwin":
		fmt.Fprintln(out, "On macOS, keep `illion start` running in a terminal, or create a launchd agent for it.")
	default:
		fmt.Fprintln(out, "Keep `illion start` running with your system's service manager.")
	}
	fmt.Fprintln(out, "Set API keys as environment variables before starting it.")
}

func chownTree(root string, u *user.User) {
	uid, gid := atoi(u.Uid), atoi(u.Gid)
	if uid < 0 || gid < 0 {
		return
	}
	filepath.Walk(root, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			os.Lchown(p, uid, gid)
		}
		return nil
	})
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}
