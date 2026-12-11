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

const help = `zmxctl — install and upgrade zmx while keeping existing sessions on their original version.

Usage:
  zmxctl setup [--system | --prefix DIR] [VERSION]  Install the manager and zmx
  zmxctl install VERSION                         Select a specific zmx version
  zmxctl update                                  Select the latest stable version
  zmxctl check                                   Check the latest upstream version
  zmxctl status                                  Show the default version and PATH
  zmxctl versions                                List installed versions
  zmxctl rollback                                Restore the previous default
  zmxctl sessions                                List your sessions and their versions
  zmxctl adopt VERSION [SOCKET_DIR]               Register a pre-manager socket directory
  zmxctl exec VERSION COMMAND [ARG...]            Run zmx in one managed version
  zmxctl help                                    Show this help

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
		return errors.New("usage: zmxctl setup [--system | --prefix DIR] [VERSION]")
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
	return (installation{dir: dir}).setup(executable, strings.TrimPrefix(flags.Arg(0), "v"))
}

func (i installation) control(args []string) error {
	command, args := args[0], args[1:]
	switch command {
	case "install":
		if len(args) != 1 || !validVersion(strings.TrimPrefix(args[0], "v")) {
			return errors.New("usage: zmxctl install VERSION")
		}
		return i.selectVersion(strings.TrimPrefix(args[0], "v"))
	case "adopt":
		if len(args) < 1 || len(args) > 2 {
			return errors.New("usage: zmxctl adopt VERSION [SOCKET_DIR]")
		}
		socketDir := ""
		if len(args) == 2 {
			socketDir = args[1]
		}
		return i.adopt(strings.TrimPrefix(args[0], "v"), socketDir)
	case "exec":
		if len(args) < 2 {
			return errors.New("usage: zmxctl exec VERSION COMMAND [ARG...]")
		}
		return i.execVersion(strings.TrimPrefix(args[0], "v"), args[1:])
	case "update", "check", "status", "versions", "rollback", "sessions":
		if len(args) != 0 {
			return fmt.Errorf("usage: zmxctl %s", command)
		}
	default:
		return fmt.Errorf("unknown command %q; run zmxctl help", command)
	}
	state, err := i.readState()
	if err != nil {
		return err
	}
	switch command {
	case "update":
		return i.selectVersion("")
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
