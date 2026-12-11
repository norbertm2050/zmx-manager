package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

type sessionSpace struct {
	Version string
	Dir     string
}

type session struct {
	name string
	sessionSpace
}

type sessionRuntime struct {
	install   installation
	defaultV  string
	dir       string
	namespace string
}

func (i installation) runtime(version string) (sessionRuntime, error) {
	namespace := os.Getenv("ZMX_DIR")
	if namespace == os.Getenv("ZMX_MANAGER_SOCKET") {
		namespace = os.Getenv("ZMX_MANAGER_NAMESPACE")
	}
	if namespace != "" {
		if !filepath.IsAbs(namespace) {
			return sessionRuntime{}, errors.New("ZMX_DIR must be an absolute path")
		}
		namespace = filepath.Clean(namespace)
	}
	// Keep socket paths short, even on macOS where TMPDIR is often long.
	hash := sha256.Sum256([]byte(namespace))
	dir := fmt.Sprintf("/tmp/%s%d-%x", i.runtimePrefix(), os.Geteuid(), hash[:4])
	if _, err := os.Stat(i.path(".legacy-runtimes")); err == nil {
		oldHash := sha256.Sum256([]byte(i.dir + "\x00" + namespace))
		oldDir := fmt.Sprintf("/tmp/zmxm-%d-%x", os.Geteuid(), oldHash[:8])
		if _, err := os.Lstat(oldDir); err == nil {
			dir = oldDir
		} else if !errors.Is(err, os.ErrNotExist) {
			return sessionRuntime{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return sessionRuntime{}, err
	}
	r := sessionRuntime{install: i, defaultV: version, dir: dir, namespace: namespace}
	return r, privateDir(dir)
}

func privateDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return ownedDirectory(dir, 0077)
}

func (r sessionRuntime) managed(version string) sessionSpace {
	return sessionSpace{Version: version, Dir: filepath.Join(r.dir, version)}
}

func (r sessionRuntime) sessionLock(name string) (*os.File, error) {
	hash := sha256.Sum256([]byte(name))
	return takeLock(filepath.Join(r.dir, fmt.Sprintf(".session-%x", hash[:16])))
}

func (r sessionRuntime) legacy() (sessionSpace, error) {
	var space sessionSpace
	data, err := os.ReadFile(filepath.Join(r.dir, "legacy.json"))
	if errors.Is(err, os.ErrNotExist) {
		return space, nil
	}
	if err != nil {
		return space, err
	}
	if err := json.Unmarshal(data, &space); err != nil {
		return space, err
	}
	if !validVersion(space.Version) || !filepath.IsAbs(space.Dir) {
		return space, errors.New("invalid legacy zmx registration")
	}
	err = ownedDirectory(space.Dir, 0022)
	if errors.Is(err, os.ErrNotExist) {
		return sessionSpace{}, nil
	}
	return space, err
}

func (i installation) adopt(version, dir string) error {
	lease, err := i.binaryLease(version, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer lease.Close()
	r, err := i.runtime(version)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = r.namespace
		switch {
		case dir != "":
		case os.Getenv("XDG_RUNTIME_DIR") != "":
			dir = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "zmx")
		default:
			dir = filepath.Join(os.TempDir(), fmt.Sprintf("zmx-%d", os.Getuid()))
		}
	}
	if !filepath.IsAbs(dir) {
		return errors.New("legacy socket directory must be an absolute path")
	}
	dir = filepath.Clean(dir)
	if err := ownedDirectory(dir, 0022); err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return err
	}
	root, err := filepath.EvalSymlinks(r.dir)
	if err != nil {
		return err
	}
	if canonical == root || strings.HasPrefix(canonical, root+"/") {
		return errors.New("legacy socket directory is already managed")
	}
	lock, err := takeLock(filepath.Join(r.dir, ".adopt.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	existing, err := r.legacy()
	if err != nil {
		return err
	}
	space := sessionSpace{Version: version, Dir: dir}
	if existing.Dir != "" && existing != space {
		return fmt.Errorf("legacy directory already registered for %s: %s", existing.Version, existing.Dir)
	}
	data, err := json.Marshal(space)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(r.dir, "legacy.json"), strings.NewReader(string(data)+"\n"), 0600); err != nil {
		return err
	}
	fmt.Printf("Registered zmx %s sessions in %s\n", version, dir)
	return nil
}

func (r sessionRuntime) spaces() ([]sessionSpace, error) {
	versions, err := r.install.versions()
	if err != nil {
		return nil, err
	}
	spaces := make([]sessionSpace, 0, len(versions)+1)
	for _, version := range versions {
		space := r.managed(version)
		err := ownedDirectory(space.Dir, 0077)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		spaces = append(spaces, space)
	}
	legacy, err := r.legacy()
	if legacy.Dir != "" {
		spaces = append(spaces, legacy)
	}
	return spaces, err
}

func socketActive(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return false, err
	}
	// Test presence at the transport layer without sending zmx IPC messages.
	conn, err := net.DialTimeout("unix", path, 150*time.Millisecond)
	if err == nil {
		conn.Close()
		return true, nil
	}
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) {
		return false, nil
	}
	// A busy socket may refuse new connections temporarily. Keep its owner.
	var netErr net.Error
	if errors.Is(err, syscall.EAGAIN) || (errors.As(err, &netErr) && netErr.Timeout()) {
		return true, nil
	}
	return false, err
}

func (r sessionRuntime) find(name string) (sessionSpace, error) {
	spaces, err := r.spaces()
	if err != nil {
		return sessionSpace{}, err
	}
	var found sessionSpace
	for _, space := range spaces {
		active, err := socketActive(filepath.Join(space.Dir, name))
		if err != nil {
			return sessionSpace{}, err
		}
		if active {
			if found.Dir != "" {
				return sessionSpace{}, fmt.Errorf("session %q exists in multiple socket directories; select the original client explicitly", name)
			}
			found = space
		}
	}
	return found, nil
}

func (r sessionRuntime) sessions() ([]session, error) {
	spaces, err := r.spaces()
	if err != nil {
		return nil, err
	}
	var sessions []session
	for _, space := range spaces {
		entries, err := os.ReadDir(space.Dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSocket == 0 {
				continue
			}
			active, err := socketActive(filepath.Join(space.Dir, entry.Name()))
			if err != nil {
				return nil, err
			}
			if active {
				sessions = append(sessions, session{name: entry.Name(), sessionSpace: space})
			}
		}
	}
	slices.SortStableFunc(sessions, func(a, b session) int { return strings.Compare(a.name, b.name) })
	return sessions, nil
}

func (r sessionRuntime) list(short bool) error {
	sessions, err := r.sessions()
	if err != nil {
		return err
	}
	prefix := os.Getenv("ZMX_SESSION_PREFIX")
	if short {
		var last string
		for _, s := range sessions {
			if s.name != last && strings.HasPrefix(s.name, prefix) {
				fmt.Println(strings.TrimPrefix(s.name, prefix))
				last = s.name
			}
		}
		return nil
	}
	if len(sessions) == 0 {
		fmt.Println("No active sessions.")
		return nil
	}
	fmt.Println("SESSION\tVERSION")
	for _, s := range sessions {
		fmt.Printf("%s\t%s\n", s.name, s.Version)
	}
	return nil
}

func (r sessionRuntime) command(space sessionSpace, args []string, fullNames bool) *exec.Cmd {
	cmd := exec.Command(r.install.binary(space.Version), args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(),
		"ZMX_DIR="+space.Dir,
		"ZMX_MANAGER_SOCKET="+space.Dir,
		"ZMX_MANAGER_NAMESPACE="+r.namespace,
	)
	if fullNames {
		cmd.Env = append(cmd.Env, "ZMX_SESSION_PREFIX=")
	}
	return cmd
}

func (r sessionRuntime) launch(space sessionSpace, args []string, fullNames bool) error {
	if space == r.managed(space.Version) {
		if err := privateDir(space.Dir); err != nil {
			return err
		}
	}
	cmd := r.command(space, args, fullNames)
	lease, err := r.install.binaryLease(space.Version, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer lease.Close()
	// Keep the lease in the native client across exec without a supervisor.
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, lease.Fd(), syscall.F_SETFD, 0)
	if errno != 0 {
		return errno
	}
	return syscall.Exec(cmd.Path, cmd.Args, cmd.Environ())
}

func (i installation) execVersion(version string, args []string) error {
	if !i.hasVersion(version) {
		return fmt.Errorf("zmx %q is unavailable", version)
	}
	r, err := i.runtime(version)
	if err != nil {
		return err
	}
	return r.launch(r.managed(version), args, false)
}

func (r sessionRuntime) startSession(space sessionSpace, args, shellEnv []string, socket string, lock *os.File) error {
	if err := privateDir(space.Dir); err != nil {
		return err
	}
	cmd := r.command(space, args, false)
	cmd.Env = append(cmd.Env, shellEnv...)
	lease, err := r.install.binaryLease(space.Version, syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer lease.Close()
	cmd.ExtraFiles = []*os.File{lease}
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	if err := cmd.Start(); err != nil {
		return err
	}
	lease.Close()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	probe := ticker.C
	for {
		select {
		case err := <-done:
			return err
		case sig := <-signals:
			_ = cmd.Process.Signal(sig)
		case <-probe:
			active, _ := socketActive(socket)
			if active {
				lock.Close()
				probe = nil
			}
		}
	}
}
