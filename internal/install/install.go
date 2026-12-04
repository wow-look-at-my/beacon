// Package install writes the files that start beacon at login: a systemd
// user unit and XDG autostart entry on Linux, LaunchAgents on macOS.
package install

import (
	"bytes"
	"embed"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/template"
)

//go:embed templates/*
var templates embed.FS

// Options says what to install.
type Options struct {
	OS         string
	Home       string
	Exe        string
	// Path is the PATH of the shell that installs.
	Path       string
	DaemonArgs []string
	TrayArgs   []string
	NoDaemon   bool
	NoTray     bool
}

// File is one file to write.
type File struct {
	Path string
	Body []byte
}

// Plan is the files and the commands that start them. Spawn commands run
// in the background and outlive the installer.
type Plan struct {
	Files    []File
	Commands [][]string
	Spawn    [][]string
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func render(name string, data any) ([]byte, error) {
	t, err := template.New(name).Funcs(template.FuncMap{"xml": xmlEscape}).ParseFS(templates, "templates/"+name)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// quote joins a command line for systemd ExecStart and desktop Exec. Both
// split on spaces and accept double quotes.
func quote(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"\\") {
			a = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(a) + `"`
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

// servicePath is the PATH a service gets: the directory of the binary, then
// the PATH of the installing shell, then the defaults. A check command then
// finds beacon and the tools beside it by name.
func servicePath(o Options, defaults ...string) string {
	dirs := append([]string{filepath.Dir(o.Exe)}, filepath.SplitList(o.Path)...)
	var out []string
	for _, d := range append(dirs, defaults...) {
		if filepath.IsAbs(d) && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return strings.Join(out, string(filepath.ListSeparator))
}

// Make builds the plan for o without touching the disk.
func Make(o Options) (Plan, error) {
	if o.NoDaemon && o.NoTray {
		return Plan{}, fmt.Errorf("nothing to install: --no-daemon and --no-tray are both set")
	}
	// beacon is an Actually Portable Executable.
	daemon := append([]string{"/bin/sh", o.Exe, "daemon"}, o.DaemonArgs...)
	tray := append([]string{"/bin/sh", o.Exe, "tray"}, o.TrayArgs...)
	switch o.OS {
	case "linux":
		return linux(o, daemon, tray)
	case "darwin":
		return darwin(o, daemon, tray)
	}
	return Plan{}, fmt.Errorf("install supports linux and darwin, not %s", o.OS)
}

func linux(o Options, daemon, tray []string) (Plan, error) {
	var p Plan
	path := servicePath(o, "/usr/local/sbin", "/usr/local/bin", "/usr/sbin", "/usr/bin", "/sbin", "/bin")
	// systemd reads % as a specifier.
	env := strings.ReplaceAll(quote([]string{"PATH=" + path}), "%", "%%")
	data := map[string]string{"DaemonCmd": quote(daemon), "TrayCmd": quote(tray), "Env": env}
	add := func(tmpl, path string) error {
		b, err := render(tmpl, data)
		if err != nil {
			return err
		}
		p.Files = append(p.Files, File{Path: path, Body: b})
		return nil
	}
	if !o.NoDaemon {
		if err := add("beacon.service", filepath.Join(o.Home, ".config", "systemd", "user", "beacon.service")); err != nil {
			return p, err
		}
		p.Commands = append(p.Commands,
			[]string{"systemctl", "--user", "daemon-reload"},
			[]string{"systemctl", "--user", "enable", "--now", "beacon.service"},
			[]string{"systemctl", "--user", "restart", "beacon.service"})
	}
	if !o.NoTray {
		if err := add("beacon-tray.desktop", filepath.Join(o.Home, ".config", "autostart", "beacon-tray.desktop")); err != nil {
			return p, err
		}
		if err := add("beacon.desktop", filepath.Join(o.Home, ".local", "share", "applications", "beacon.desktop")); err != nil {
			return p, err
		}
		// A tray that runs holds the lock. --replace stops it first.
		p.Spawn = append(p.Spawn, append(slices.Clone(tray), "--replace"))
	}
	return p, nil
}

func darwin(o Options, daemon, tray []string) (Plan, error) {
	var p Plan
	agents := filepath.Join(o.Home, "Library", "LaunchAgents")
	logs := filepath.Join(o.Home, "Library", "Logs")
	path := servicePath(o, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	add := func(label string, args []string) error {
		b, err := render("agent.plist", map[string]any{"Label": label, "Args": args, "Path": path, "Log": filepath.Join(logs, label+".log")})
		if err != nil {
			return err
		}
		file := filepath.Join(agents, label+".plist")
		p.Files = append(p.Files, File{Path: file, Body: b})
		p.Commands = append(p.Commands,
			[]string{"launchctl", "bootout", "gui/" + fmt.Sprint(os.Getuid()), file},
			[]string{"launchctl", "bootstrap", "gui/" + fmt.Sprint(os.Getuid()), file})
		return nil
	}
	if !o.NoDaemon {
		if err := add("io.beacon.daemon", daemon); err != nil {
			return p, err
		}
	}
	if !o.NoTray {
		if err := add("io.beacon.tray", tray); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Write writes every file of the plan.
func (p Plan) Write() error {
	for _, f := range p.Files {
		if err := os.MkdirAll(filepath.Dir(f.Path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(f.Path, f.Body, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Run runs the start commands. A launchctl bootout of an agent that is not
// loaded fails, and that failure is expected.
func (p Plan) Run(out *os.File) error {
	for _, c := range p.Commands {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Stdout, cmd.Stderr = out, out
		err := cmd.Run()
		if err != nil && !(c[0] == "launchctl" && c[1] == "bootout") {
			return fmt.Errorf("%s: %w", strings.Join(c, " "), err)
		}
	}
	for _, c := range p.Spawn {
		cmd := exec.Command(c[0], c[1:]...)
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(c, " "), err)
		}
		_ = cmd.Process.Release()
	}
	return nil
}
