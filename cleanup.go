package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

var oldRuntimeName = regexp.MustCompile(`^zmxm-[0-9]+-[a-f0-9]{16}$`)

func (i installation) runtimePrefix() string {
	hash := sha256.Sum256([]byte(i.dir))
	return fmt.Sprintf("zmxm-%x-", hash[:6])
}

func (i installation) binaryLease(version string, mode int) (*os.File, error) {
	if !validVersion(version) {
		return nil, fmt.Errorf("invalid zmx version %q", version)
	}
	path := i.binary(version)
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(file.Fd()), mode)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err == nil {
		var openInfo, pathInfo os.FileInfo
		openInfo, err = file.Stat()
		if err == nil {
			pathInfo, err = os.Lstat(path)
		}
		if err == nil && (!pathInfo.Mode().IsRegular() || !os.SameFile(openInfo, pathInfo)) {
			err = fmt.Errorf("zmx %s changed while opening", version)
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func (i installation) maybeCollect() {
	// Only installation owners can remove releases. Shared installations
	// are collected during a privileged update or gc across all users.
	if ownedDirectory(i.dir, 0022) == nil {
		if err := i.collectWithLock(syscall.LOCK_EX | syscall.LOCK_NB); err != nil && !errors.Is(err, syscall.EWOULDBLOCK) {
			fmt.Fprintf(os.Stderr, "zmx-manager: cleanup: %v\n", err)
		}
	}
}

func (i installation) collect() error {
	return i.collectWithLock(syscall.LOCK_EX)
}

func (i installation) collectWithLock(mode int) error {
	lock, err := lockFile(i.path(".install.lock"), mode)
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := i.readState()
	if err != nil {
		return err
	}
	versions, err := i.versions()
	if err != nil || len(versions) <= 1 {
		return err
	}
	for _, version := range versions {
		if version != state.Current {
			if err := i.collectVersion(version); err != nil {
				return err
			}
		}
	}
	return nil
}

func (i installation) runtimeDirectories() ([]string, error) {
	var dirs []string
	previousLayout := false
	if _, err := os.Stat(i.path(".legacy-runtimes")); err == nil {
		previousLayout = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	entries, err := os.ReadDir("/tmp")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !(strings.HasPrefix(name, i.runtimePrefix()) || (previousLayout && oldRuntimeName.MatchString(name))) {
			continue
		}
		dirs = append(dirs, filepath.Join("/tmp", name))
	}
	return dirs, nil
}

func (i installation) collectVersion(version string) error {
	lease, err := i.binaryLease(version, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lease.Close()
	dirs, err := i.runtimeDirectories()
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		inUse, err := runtimeUsesVersion(dir, version)
		// An unreadable namespace may contain another user's active socket.
		if inUse || err != nil {
			return nil
		}
	}

	// Remove just the official binary and the empty directory around it.
	dir := filepath.Dir(i.binary(version))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 1 || entries[0].Name() != "zmx" {
		return fmt.Errorf("unexpected files in %s", dir)
	}
	if err := os.Remove(i.binary(version)); err != nil {
		return err
	}
	if err := os.Remove(dir); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Removed unused zmx %s\n", version)
	return nil
}

func runtimeUsesVersion(dir, version string) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return false, fmt.Errorf("unsafe runtime directory %s", dir)
	}
	uid := info.Sys().(*syscall.Stat_t).Uid
	active, err := hasActiveSockets(filepath.Join(dir, version), uid)
	if active || err != nil {
		return active, err
	}
	// A registered pre-manager socket directory can also need this release.
	path := filepath.Join(dir, "legacy.json")
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Uid != uid {
		return false, fmt.Errorf("unsafe legacy registration %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, 8192))
	if err != nil {
		return false, err
	}
	var registered sessionSpace
	if err := json.Unmarshal(data, &registered); err != nil {
		return false, err
	}
	if registered.Version != version {
		return false, nil
	}
	if !filepath.IsAbs(registered.Dir) {
		return false, fmt.Errorf("invalid legacy registration %s", path)
	}
	return hasActiveSockets(registered.Dir, uid)
}

func hasActiveSockets(dir string, uid uint32) (bool, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uid || info.Mode().Perm()&0022 != 0 {
		return false, fmt.Errorf("unsafe socket directory %s", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSocket != 0 {
			active, err := socketActive(filepath.Join(dir, entry.Name()))
			if active || err != nil {
				return active, err
			}
		}
	}
	return false, nil
}
