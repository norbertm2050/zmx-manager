package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const help = `zmx-manager — rolling upgrades for zmx.

Usage:
  zmx-manager setup [--system | --prefix DIR] [VERSION]  Install the manager and zmx
  zmx-manager install VERSION                          Select a specific zmx version
  zmx-manager update                                   Select the latest stable version
  zmx-manager check                                    Check the latest upstream version
  zmx-manager status                                   Show the default version and PATH
  zmx-manager versions                                 List installed versions
  zmx-manager rollback                                 Restore the previous default
  zmx-manager sessions                                 List your sessions and their versions
  zmx-manager gc                                       Remove unused non-default versions
  zmx-manager completions SHELL                        Print Bash, Zsh or Fish completion
  zmx-manager adopt VERSION [SOCKET_DIR]                Register a pre-manager socket directory
  zmx-manager exec VERSION COMMAND [ARG...]             Run zmx in one managed version
  zmx-manager help                                     Show this help

Use zmx attach NAME to start or reconnect, and zmx list to see all sessions.
Setup defaults to ~/.local/share/zmx-manager. System setup uses /opt/zmx-manager.
`

func main() {
	args := os.Args[1:]
	router := filepath.Base(os.Args[0]) == "zmx"
	if !router && (len(args) == 0 || slices.Contains([]string{"help", "--help", "-h"}, args[0])) {
		fmt.Print(help)
		return
	}

	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if err == nil {
		install := installation{dir: filepath.Dir(filepath.Dir(executable))}
		switch {
		case router:
			err = install.route(args)
		case args[0] == "setup":
			err = setup(executable, args[1:])
		case len(args) == 2 && (args[1] == "--help" || args[1] == "-h"):
			fmt.Print(help)
			return
		default:
			err = install.control(args)
		}
	}
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return
	}
	var processError *exec.ExitError
	if errors.As(err, &processError) {
		status := processError.Sys().(syscall.WaitStatus)
		if status.Signaled() {
			os.Exit(128 + int(status.Signal()))
		}
		os.Exit(status.ExitStatus())
	}
	fmt.Fprintf(os.Stderr, "%s: %v\n", filepath.Base(os.Args[0]), err)
	os.Exit(1)
}

func setup(executable string, args []string) error {
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(flags.Output(), help) }
	system := flags.Bool("system", false, "install for all users")
	prefix := flags.String("prefix", "", "use a custom installation directory")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 || (*system && *prefix != "") {
		return errors.New("usage: zmx-manager setup [--system | --prefix DIR] [VERSION]")
	}
	dir := *prefix
	switch {
	case *system:
		if os.Geteuid() != 0 {
			return errors.New("system setup requires sudo")
		}
		dir = "/opt/zmx-manager"
	case dir == "":
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, ".local", "share", "zmx-manager")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := (installation{dir: dir}).setup(executable, strings.TrimPrefix(flags.Arg(0), "v")); err != nil {
		return err
	}
	if !*system && *prefix == "" {
		return linkUserCommands(dir)
	}
	printPath(filepath.Join(dir, "bin"))
	return nil
}

func (i installation) control(args []string) error {
	command, args := args[0], args[1:]
	switch command {
	case "install":
		if len(args) != 1 || !validVersion(strings.TrimPrefix(args[0], "v")) {
			return errors.New("usage: zmx-manager install VERSION")
		}
		return i.selectVersion(strings.TrimPrefix(args[0], "v"))
	case "adopt":
		if len(args) < 1 || len(args) > 2 {
			return errors.New("usage: zmx-manager adopt VERSION [SOCKET_DIR]")
		}
		socketDir := ""
		if len(args) == 2 {
			socketDir = args[1]
		}
		return i.adopt(strings.TrimPrefix(args[0], "v"), socketDir)
	case "exec":
		if len(args) < 2 {
			return errors.New("usage: zmx-manager exec VERSION COMMAND [ARG...]")
		}
		return i.execVersion(strings.TrimPrefix(args[0], "v"), args[1:])
	case "completions":
		if len(args) != 1 {
			return errors.New("usage: zmx-manager completions bash|zsh|fish")
		}
		return i.completions(args[0])
	case "gc", "update", "check", "status", "versions", "rollback", "sessions":
		if len(args) != 0 {
			return fmt.Errorf("usage: zmx-manager %s", command)
		}
	default:
		return fmt.Errorf("unknown command %q; run zmx-manager help", command)
	}
	state, err := i.readState()
	if err != nil {
		return err
	}
	switch command {
	case "update":
		if err := i.selectVersion(""); err != nil {
			return err
		}
		return i.collect()
	case "gc":
		return i.collect()
	case "check":
		latest, err := latestVersion()
		if err != nil {
			return err
		}
		fmt.Printf("Default: %s\nLatest:  %s\n", state.Current, latest)
	case "status":
		fmt.Printf("Default:  %s\nPrevious: %s\nBin:      %s\n", state.Current, state.Previous, i.path("bin"))
		path, err := exec.LookPath("zmx")
		if err != nil {
			fmt.Println("PATH:     add the bin directory above")
		} else {
			fmt.Printf("PATH:     %s\n", path)
			if !commandUses("zmx", i.path("bin", "zmx")) {
				fmt.Println("PATH is using a different zmx installation.")
				printPath(i.path("bin"))
			}
		}
	case "versions":
		versions, err := i.versions()
		if err != nil {
			return err
		}
		for _, version := range versions {
			marker := ""
			if version == state.Current {
				marker = " (default)"
			} else if version == state.Previous {
				marker = " (previous)"
			}
			fmt.Println(version + marker)
		}
	case "rollback":
		return i.rollback()
	case "sessions":
		r, err := i.runtime(state.Current)
		if err != nil {
			return err
		}
		return r.list(false)
	}
	return nil
}
