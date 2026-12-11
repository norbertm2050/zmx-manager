package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

func (i installation) route(args []string) error {
	state, err := i.readState()
	if err != nil {
		return err
	}
	r, err := i.runtime(state.Current)
	if err != nil {
		return err
	}
	defaultSpace := r.managed(state.Current)
	if len(args) == 0 {
		return r.list(false)
	}
	command := args[0]
	switch command {
	case "list", "ls", "l":
		if slices.ContainsFunc(args[1:], isHelp) {
			return r.launch(defaultSpace, []string{"help"}, false)
		}
		return r.list(slices.Contains(args[1:], "--short"))
	case "help", "h", "--help", "-h":
		return r.launch(defaultSpace, []string{"help"}, false)
	case "kill", "k", "wait", "w", "tail", "t":
		if slices.ContainsFunc(args[1:], isHelp) {
			return r.launch(defaultSpace, []string{"help"}, false)
		}
		err := r.routeMany(command, args[1:])
		if err == nil && (command == "kill" || command == "k") {
			i.maybeCollect()
		}
		return err
	case "version", "v", "-v", "--version", "detach", "d":
		if current := os.Getenv("ZMX_SESSION"); current != "" {
			if !validSessionName(current) {
				return errors.New("invalid ZMX_SESSION value")
			}
			space, err := r.find(current)
			if err != nil {
				return err
			}
			if space.Dir != "" {
				return r.launch(space, args, command == "d" || command == "detach")
			}
		}
		return r.launch(defaultSpace, args, false)
	}

	nameIndex, create, wantsHelp := sessionArgument(args)
	if wantsHelp {
		return r.launch(defaultSpace, []string{"help"}, false)
	}
	if nameIndex < 0 {
		return r.launch(defaultSpace, args, false)
	}
	prefix := os.Getenv("ZMX_SESSION_PREFIX")
	current := os.Getenv("ZMX_SESSION")
	fullName := prefix
	if nameIndex < len(args) {
		fullName += args[nameIndex]
	}
	resolveCurrent := command == "history" || command == "hi" ||
		command == "print-env" || command == "get" || command == "g" ||
		command == "clear" || command == "cl" || command == "set"
	if resolveCurrent && validSessionName(current) && (nameIndex >= len(args) || args[nameIndex] == ".") {
		if nameIndex < len(args) {
			args[nameIndex] = current
		} else {
			args = append(args, current)
		}
		fullName = current
		prefix = ""
	}
	if !validSessionName(fullName) {
		if fullName == "" {
			return r.launch(defaultSpace, args, false)
		}
		return fmt.Errorf("invalid session name %q", fullName)
	}
	if !create {
		space, err := r.find(fullName)
		if err != nil {
			return err
		}
		if space.Dir == "" {
			space = defaultSpace
		}
		return r.launch(space, args, prefix == "")
	}

	// Serialize the creation of each name across versions until its socket
	// is listening. An install or rollback can proceed while users attach.
	lock, err := r.sessionLock(fullName)
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err = i.readState()
	if err != nil {
		return err
	}
	defaultSpace = r.managed(state.Current)
	space, err := r.find(fullName)
	if err != nil {
		return err
	}
	attach := command == "attach" || command == "a"
	client := space
	if client.Dir == "" {
		client = defaultSpace
	}
	if attach && nameIndex > 1 && compareVersions(client.Version, "0.8.0") < 0 {
		return fmt.Errorf("zmx %s does not support attach --labels", client.Version)
	}
	if attach && current != "" {
		if !validSessionName(current) {
			return errors.New("invalid ZMX_SESSION value")
		}
		currentSpace, err := r.find(current)
		if err != nil {
			return err
		}
		if prefix != "" || space.Dir == "" || space != currentSpace {
			return errors.New("detach from your current session first, then run zmx attach from the outer terminal")
		}
	}
	if space.Dir != "" {
		return r.launch(space, args, false)
	}
	socket := filepath.Join(defaultSpace.Dir, fullName)
	limit := len(syscall.RawSockaddrUnix{}.Path) - 1
	if len(socket) > limit {
		return fmt.Errorf("session name %q is too long for its socket path", fullName)
	}
	var shellEnv []string
	if attach && nameIndex == len(args)-1 {
		args, shellEnv, err = i.promptShell(args)
		if err != nil {
			return err
		}
	}
	err = r.startSession(defaultSpace, args, shellEnv, socket, lock)
	lock.Close()
	i.maybeCollect()
	return err
}

func isHelp(arg string) bool { return arg == "-h" || arg == "--help" }

func validSessionName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

func sessionArgument(args []string) (index int, create, help bool) {
	switch args[0] {
	case "attach", "a":
		for n := 1; n < len(args); n++ {
			switch {
			case isHelp(args[n]):
				return -1, false, true
			case args[n] == "--labels":
				n++
			case strings.HasPrefix(args[n], "--labels="):
			default:
				return n, true, false
			}
		}
		return len(args), true, false
	case "history", "hi", "print-env":
		for n := 1; n < len(args); n++ {
			switch args[n] {
			case "--help", "-h":
				return -1, false, true
			case "--scrollback":
				n++
			case "--vt", "--html", "--screen", "-s", "--shell":
			default:
				return n, false, false
			}
		}
		return len(args), false, false
	case "run", "r", "write", "wr", "send", "s", "print", "p", "get", "g", "set", "clear", "cl":
		creates := slices.Contains([]string{"run", "r", "write", "wr"}, args[0])
		return 1, creates, len(args) > 1 && isHelp(args[1])
	default:
		return -1, false, false
	}
}

type invocation struct {
	space sessionSpace
	args  []string
}

func (r sessionRuntime) routeMany(command string, args []string) error {
	isKill := command == "kill" || command == "k"
	isWait := command == "wait" || command == "w"
	force := isKill && slices.Contains(args, "--force")
	if force {
		args = slices.DeleteFunc(args, func(arg string) bool { return arg == "--force" })
	}
	if len(args) == 0 {
		if !isWait {
			return errors.New("session name required")
		}
		args = []string{"*"}
	}
	sessions, err := r.sessions()
	if err != nil {
		return err
	}
	defaultSpace := r.managed(r.defaultV)
	prefix := os.Getenv("ZMX_SESSION_PREFIX")
	groups := make(map[sessionSpace][]string)
	var spaces []sessionSpace
	add := func(space sessionSpace, name string) {
		if _, exists := groups[space]; !exists {
			spaces = append(spaces, space)
		}
		if !slices.Contains(groups[space], name) {
			groups[space] = append(groups[space], name)
		}
	}
	for _, arg := range args {
		name := prefix + arg
		if !validSessionName(name) {
			return fmt.Errorf("invalid session name %q", name)
		}
		pattern := (isKill || isWait) && strings.HasSuffix(name, "*")
		found := make(map[string]sessionSpace)
		for _, s := range sessions {
			if name != s.name && !(pattern && strings.HasPrefix(s.name, strings.TrimSuffix(name, "*"))) {
				continue
			}
			if previous, exists := found[s.name]; exists && previous != s.sessionSpace {
				return fmt.Errorf("session %q exists in multiple socket directories; select the original client explicitly", s.name)
			}
			found[s.name] = s.sessionSpace
			add(s.sessionSpace, s.name)
		}
		if len(found) == 0 {
			switch {
			case isWait:
				add(defaultSpace, name)
			case !pattern && force:
				add(defaultSpace, name)
			case !pattern:
				return fmt.Errorf("session %q not found", name)
			}
		}
	}
	if len(spaces) == 0 {
		return errors.New("no matching sessions")
	}
	var calls []invocation
	for _, space := range spaces {
		names := groups[space]
		if isKill {
			// Older zmx clients accept one session per kill call.
			for _, name := range names {
				call := []string{"kill", name}
				if force {
					call = append(call, "--force")
				}
				calls = append(calls, invocation{space, call})
			}
		} else {
			calls = append(calls, invocation{space, append([]string{command}, names...)})
		}
	}
	if len(calls) == 1 && !isKill {
		return r.launch(calls[0].space, calls[0].args, true)
	}
	var failures []error
	for _, call := range calls {
		if call.space == r.managed(call.space.Version) {
			if err := privateDir(call.space.Dir); err != nil {
				return err
			}
		}
	}
	if isKill {
		for _, call := range calls {
			failures = append(failures, r.kill(call))
		}
	} else {
		signals := make(chan error, len(calls))
		for _, call := range calls {
			go func() { signals <- r.command(call.space, call.args, true).Run() }()
		}
		for range calls {
			failures = append(failures, <-signals)
		}
	}
	return errors.Join(failures...)
}

func (r sessionRuntime) kill(call invocation) error {
	name := call.args[1]
	lock, err := r.sessionLock(name)
	if err != nil {
		return err
	}
	defer lock.Close()
	// Some older clients return as soon as the termination message is sent.
	// Wait for the old listener to close before allowing a new attach.
	if err := r.command(call.space, call.args, true).Run(); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(40 * time.Millisecond) {
		active, err := socketActive(filepath.Join(call.space.Dir, name))
		if err != nil || !active {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("session %q still has a listening socket", name)
		}
	}
}
