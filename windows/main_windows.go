package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

const version = "0.1.1"

const usage = `zmx for Windows — native persistent console sessions

  [a]ttach NAME [COMMAND [ARG...]]
  [a]ttach NAME --shell cmd|powershell|pwsh
  [r]un NAME [-d] COMMAND [ARG...]
  [l]ist|ls [--short]
  [d]etach [NAME]
  [k]ill NAME...
  [s]end NAME TEXT...
  [hi]story NAME [--vt]
  [v]ersion
  [h]elp

New sessions start PowerShell by default, or CMD if PowerShell is unavailable.
Run queues input in the session and returns after delivery.

Press Ctrl+\ to detach and run zmx attach NAME again to reconnect.
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "zmx:", err)
		os.Exit(1)
	}
}

func trace(format string, args ...any) {
	if path := os.Getenv("ZMX_DEBUG_LOG"); path != "" {
		file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err == nil {
			fmt.Fprintf(file, "%d %s\n", os.Getpid(), fmt.Sprintf(format, args...))
			file.Close()
		}
	}
}

func run(args []string) error {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch args[0] {
	case "help", "h", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "v", "-v", "--version":
		fmt.Printf("zmx\t%s (Windows)\n", version)
		return nil
	}
	s, err := openStore()
	if err != nil {
		return err
	}
	command, args := args[0], args[1:]
	if command == "__host" {
		return s.host(args)
	}
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Print(usage)
		return nil
	}
	if command == "list" || command == "ls" || command == "l" {
		if len(args) > 1 || (len(args) == 1 && args[0] != "--short") {
			return errors.New("usage: zmx list [--short]")
		}
		return s.printSessions(len(args) == 1)
	}
	if command == "kill" || command == "k" {
		if len(args) == 0 {
			return errors.New("usage: zmx kill NAME...")
		}
		return s.killSessions(args)
	}
	name := ""
	rest := []string(nil)
	if len(args) > 0 {
		name = os.Getenv("ZMX_SESSION_PREFIX") + args[0]
		rest = args[1:]
	} else if slices.Contains([]string{"detach", "d", "history", "hi"}, command) {
		name = os.Getenv("ZMX_SESSION")
	}
	if !validName(name) {
		return fmt.Errorf("expected a valid session name; see zmx help")
	}
	switch command {
	case "attach", "a":
		shell, explicit, err := attachOptions(rest)
		if err != nil {
			return err
		}
		return s.attachClient(name, shell, explicit)
	case "run", "r":
		if len(rest) > 0 && rest[0] == "-d" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return errors.New("usage: zmx run NAME [-d] COMMAND [ARG...]")
		}
		conn, err := s.connectOrStart(name, "", nil, consoleSize())
		if err != nil {
			return err
		}
		defer conn.Close()
		_, err = exchange(conn, request{Op: "send", Data: append([]byte(strings.Join(rest, " ")), '\r')})
		return err
	case "detach", "d":
		if len(rest) != 0 {
			return errors.New("usage: zmx detach [NAME]")
		}
		_, err := s.call(name, request{Op: "detach"})
		return err
	case "send", "s":
		if len(rest) == 0 {
			return errors.New("usage: zmx send NAME TEXT...")
		}
		_, err := s.call(name, request{Op: "send", Data: []byte(strings.Join(rest, " "))})
		return err
	case "history", "hi":
		vt := len(rest) == 1 && rest[0] == "--vt"
		if len(rest) != 0 && !vt {
			return errors.New("usage: zmx history NAME [--vt]")
		}
		reply, err := s.call(name, request{Op: "history"})
		if err != nil {
			return err
		}
		if vt {
			defer enableVTOutput()()
			return writeAll(os.Stdout, reply.History)
		}
		return writeAll(os.Stdout, plainHistory(reply.History))
	default:
		return fmt.Errorf("unknown command %q; see zmx help", command)
	}
}

func (s store) killSessions(names []string) error {
	var targets []string
	prefix := os.Getenv("ZMX_SESSION_PREFIX")
	for _, arg := range names {
		name := prefix + arg
		if !validName(name) {
			return fmt.Errorf("invalid session name %q", name)
		}
		if !strings.HasSuffix(name, "*") {
			targets = append(targets, name)
			continue
		}
		sessions, err := s.sessions()
		if err != nil {
			return err
		}
		for _, session := range sessions {
			if strings.HasPrefix(strings.ToLower(session.Name), strings.ToLower(strings.TrimSuffix(name, "*"))) {
				targets = append(targets, session.Name)
			}
		}
	}
	if len(targets) == 0 {
		return errors.New("no matching sessions")
	}
	seen := map[string]bool{}
	var combined error
	for _, target := range targets {
		key := strings.ToLower(target)
		if !seen[key] {
			seen[key] = true
			combined = errors.Join(combined, s.kill(target))
		}
	}
	return combined
}

func (s store) kill(name string) error {
	reply, err := s.call(name, request{Op: "kill"})
	if err != nil {
		return err
	}
	path := s.metadataPath(reply.Session.HostID)
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(35 * time.Millisecond) {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			fmt.Printf("killed session %s\n", reply.Session.Name)
			return nil
		}
	}
	return fmt.Errorf("session %q is still shutting down", name)
}

func validName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && len(name) <= 128 &&
		name != "." && name != ".." && !strings.ContainsAny(name, `/\:`) &&
		strings.IndexFunc(name, unicode.IsControl) < 0
}

func attachOptions(args []string) (string, []string, error) {
	switch {
	case len(args) == 0:
		return "", nil, nil
	case len(args) == 2 && args[0] == "--shell":
		return args[1], nil, nil
	case args[0] == "--shell":
		return "", nil, errors.New("usage: zmx attach NAME --shell cmd|powershell|pwsh")
	case len(args) > 1 && args[0] == "--":
		return "", args[1:], nil
	default:
		return "", args, nil
	}
}

func (s store) host(args []string) error {
	if len(args) < 5 || !validName(args[0]) {
		return errors.New("invalid session host arguments")
	}
	x, errX := strconv.ParseInt(args[2], 10, 16)
	y, errY := strconv.ParseInt(args[3], 10, 16)
	if errX != nil || errY != nil || x < 1 || y < 1 {
		return errors.New("invalid console dimensions")
	}
	err := s.serve(args[0], args[1], args[5:], windows.Coord{X: int16(x), Y: int16(y)})
	if err != nil {
		_ = os.WriteFile(args[4], []byte(err.Error()), 0600)
	}
	return err
}

func (s store) printSessions(short bool) error {
	sessions, err := s.sessions()
	if err != nil {
		return err
	}
	slices.SortFunc(sessions, func(a, b metadata) int { return strings.Compare(a.Name, b.Name) })
	if short {
		prefix := os.Getenv("ZMX_SESSION_PREFIX")
		for _, session := range sessions {
			if name, ok := strings.CutPrefix(session.Name, prefix); ok {
				fmt.Println(name)
			}
		}
		return nil
	}
	if len(sessions) == 0 {
		fmt.Println("No active sessions.")
		return nil
	}
	fmt.Println("SESSION\tSHELL\tPID")
	for _, session := range sessions {
		fmt.Printf("%s\t%s\t%d\n", session.Name, session.Shell, session.PID)
	}
	return nil
}

func (s store) startHost(name, shell string, explicit []string, size windows.Coord) (net.Conn, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	log, err := os.CreateTemp(s.dir, ".startup-*")
	if err != nil {
		return nil, err
	}
	log.Close()
	defer os.Remove(log.Name())
	args := []string{"__host", name, shell, strconv.Itoa(int(size.X)), strconv.Itoa(int(size.Y)), log.Name()}
	args = append(args, explicit...)
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := exec.Command(self, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: flags}
		return cmd, cmd.Start()
	}
	flags := uint32(windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP)
	cmd, err := start(flags | windows.CREATE_BREAKAWAY_FROM_JOB)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		cmd, err = start(flags)
	}
	if err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		if conn, err := s.dial(name, 100*time.Millisecond); err == nil {
			return conn, nil
		}
		select {
		case err := <-done:
			if data, readErr := os.ReadFile(log.Name()); readErr == nil && len(data) > 0 {
				return nil, fmt.Errorf("start session: %s", data)
			}
			return nil, fmt.Errorf("session host exited: %v", err)
		default:
		}
	}
	return nil, fmt.Errorf("session %q did not start", name)
}

func consoleSize() windows.Coord {
	width, height, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width < 1 || height < 1 {
		width, height = 80, 24
	}
	return windows.Coord{X: int16(width), Y: int16(height)}
}

func enableVTOutput() func() {
	out := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(out, &mode); err != nil {
		return func() {}
	}
	_ = windows.SetConsoleMode(out, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING)
	return func() { _ = windows.SetConsoleMode(out, mode) }
}

func (s store) attachClient(name, shell string, explicit []string) error {
	if os.Getenv("ZMX_SESSION") != "" {
		return errors.New("detach from the current session before attaching")
	}
	size := consoleSize()
	conn, err := s.connectOrStart(name, shell, explicit, size)
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(8 * time.Second))
	writer := json.NewEncoder(conn)
	if err := writer.Encode(request{Op: "attach", Size: size}); err != nil {
		return err
	}
	output := bufio.NewReader(conn)
	line, err := output.ReadBytes('\n')
	if err != nil {
		return err
	}
	var reply response
	if err := json.Unmarshal(line, &reply); err != nil {
		return err
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	conn.SetDeadline(time.Time{})
	restoreOutput := enableVTOutput()
	defer restoreOutput()
	if term.IsTerminal(int(os.Stdin.Fd())) {
		state, err := term.MakeRaw(int(os.Stdin.Fd()))
		if err != nil {
			return err
		}
		defer term.Restore(int(os.Stdin.Fd()), state)
	}

	done := make(chan error, 2)
	stop := make(chan struct{})
	defer close(stop)
	var mu sync.Mutex
	send := func(req request) error {
		mu.Lock()
		defer mu.Unlock()
		conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
		return writer.Encode(req)
	}
	go func() {
		_, err := io.Copy(os.Stdout, output)
		trace("attach output ended: %v", err)
		done <- err
	}()
	go func() {
		err := sendInput(send)
		trace("attach input ended: %v", err)
		done <- err
	}()
	if term.IsTerminal(int(os.Stdout.Fd())) {
		go watchSize(stop, size, send)
	}
	err = <-done
	if errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) || errors.Is(err, windows.ERROR_BROKEN_PIPE) {
		return nil
	}
	return err
}

func (s store) connectOrStart(name, shell string, explicit []string, size windows.Coord) (net.Conn, error) {
	conn, err := s.dial(name, 200*time.Millisecond)
	if err == nil {
		return conn, nil
	}
	if !errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil, err
	}
	return s.startHost(name, shell, explicit, size)
}

func sendInput(send func(request) error) error {
	data := make([]byte, 4096)
	detachKey := os.Getenv("ZMX_NO_DETACH_KEY") == ""
	for {
		n, err := os.Stdin.Read(data)
		if n > 0 {
			end := n
			if detachKey {
				if index := bytes.IndexByte(data[:n], 0x1c); index >= 0 {
					end = index
				}
			}
			if end > 0 {
				if sendErr := send(request{Op: "input", Data: data[:end]}); sendErr != nil {
					return sendErr
				}
			}
			if end < n {
				return nil
			}
		}
		if err != nil {
			return err
		}
	}
}

func watchSize(stop <-chan struct{}, previous windows.Coord, send func(request) error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			size := consoleSize()
			if size != previous {
				previous = size
				if err := send(request{Op: "resize", Size: size}); err != nil {
					return
				}
			}
		}
	}
}
