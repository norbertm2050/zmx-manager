package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const layout = "zmx-manager 1\n"

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)

type installation struct{ dir string }

type versionState struct {
	Current  string
	Previous string
}

func validVersion(version string) bool { return versionPattern.MatchString(version) }

func compareVersions(left, right string) int {
	rightParts := strings.Split(right, ".")
	for index, part := range strings.Split(left, ".") {
		a, _ := strconv.Atoi(part)
		b, _ := strconv.Atoi(rightParts[index])
		if a != b {
			return a - b
		}
	}
	return 0
}

func (i installation) path(parts ...string) string {
	return filepath.Join(append([]string{i.dir}, parts...)...)
}

func (i installation) binary(version string) string {
	return i.path("versions", version, "zmx")
}

func (i installation) hasVersion(version string) bool {
	if !validVersion(version) {
		return false
	}
	info, err := os.Lstat(i.binary(version))
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

func (i installation) versions() ([]string, error) {
	entries, err := os.ReadDir(i.path("versions"))
	if err != nil {
		return nil, err
	}
	var versions []string
	for _, entry := range entries {
		if entry.IsDir() && i.hasVersion(entry.Name()) {
			versions = append(versions, entry.Name())
		}
	}
	slices.SortFunc(versions, compareVersions)
	return versions, nil
}

func (i installation) readState() (versionState, error) {
	var state versionState
	data, err := os.ReadFile(i.path("current.json"))
	if errors.Is(err, os.ErrNotExist) {
		return state, errors.New("no zmx installed; run zmx-manager setup")
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if !i.hasVersion(state.Current) || (state.Previous != "" && !validVersion(state.Previous)) {
		return state, errors.New("invalid zmx version selection")
	}
	return state, nil
}

func (i installation) setup(source, version string) error {
	if version != "" && !validVersion(version) {
		return fmt.Errorf("invalid version %q; use X.Y.Z", version)
	}
	if err := makeInstallDir(i.dir); err != nil {
		return err
	}
	lock, err := takeLock(i.path(".install.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()

	marker := i.path(".zmx-manager")
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		entries, err := os.ReadDir(i.dir)
		if err != nil {
			return err
		}
		if len(entries) != 1 || entries[0].Name() != ".install.lock" {
			return fmt.Errorf("setup needs an empty directory: %s", i.dir)
		}
		if err := writeFile(marker, strings.NewReader(layout), 0644); err != nil {
			return err
		}
	} else if err != nil || string(data) != layout {
		return fmt.Errorf("unrecognized installation at %s", i.dir)
	}
	for _, name := range []string{"bin", "versions"} {
		if err := makeInstallDir(i.path(name)); err != nil {
			return err
		}
	}
	if err := i.installPrompts(); err != nil {
		return err
	}
	entry := i.path("bin", "zmx")
	link, err := os.Readlink(entry)
	if !errors.Is(err, os.ErrNotExist) && (err != nil || (link != "zmxctl" && link != "zmx-manager")) {
		return fmt.Errorf("existing zmx entry at %s", entry)
	}
	if link == "zmxctl" {
		if err := writeFile(i.path(".legacy-runtimes"), strings.NewReader(""), 0644); err != nil {
			return err
		}
	}
	var state versionState
	if _, err := os.Lstat(i.path("current.json")); err == nil {
		state, err = i.readState()
		if err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if version == "" {
		version = state.Current
	}
	if err := i.activate(state, version); err != nil {
		return err
	}
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := writeFile(i.path("bin", "zmx-manager"), file, 0755); err != nil {
		return err
	}
	if link == "" {
		return os.Symlink("zmx-manager", entry)
	}
	if link == "zmxctl" {
		// Keep the established entry points functional during migration.
		return replaceLink(i.path("bin", "zmxctl"), "zmx-manager")
	}
	return nil
}

func replaceLink(path, target string) error {
	staging, err := os.MkdirTemp(filepath.Dir(path), ".link-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	link := filepath.Join(staging, "link")
	if err := os.Symlink(target, link); err != nil {
		return err
	}
	return os.Rename(link, path)
}

func linkUserCommands(dir string) error {
	bin := filepath.Join(filepath.Dir(filepath.Dir(dir)), "bin")
	if err := os.MkdirAll(bin, 0755); err != nil {
		return err
	}
	for _, name := range []string{"zmx-manager", "zmx"} {
		path := filepath.Join(bin, name)
		target := filepath.Join(dir, "bin", name)
		if err := os.Symlink(target, path); err != nil {
			if !errors.Is(err, os.ErrExist) {
				return err
			}
			if current, err := os.Readlink(path); err != nil || current != target {
				fmt.Fprintf(os.Stderr, "Existing command at %s. Use %s.\n", path, target)
			}
		}
	}
	managerBin := filepath.Join(dir, "bin")
	if !commandUses("zmx", filepath.Join(managerBin, "zmx")) ||
		!commandUses("zmx-manager", filepath.Join(managerBin, "zmx-manager")) {
		printPath(managerBin)
	}
	return nil
}

func commandUses(name, target string) bool {
	path, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	expected, err := filepath.EvalSymlinks(target)
	return err == nil && actual == expected
}

func printPath(bin string) {
	bin = strings.ReplaceAll(bin, "'", "'\"'\"'")
	fmt.Printf("Add to PATH:\n  export PATH='%s':\"$PATH\"\n  hash -r\n", bin)
}

func makeInstallDir(dir string) error {
	if os.Geteuid() != 0 {
		return os.MkdirAll(dir, 0755)
	}
	// A shared installation must have administrator-controlled ancestors.
	if dir != "/" {
		if err := makeInstallDir(filepath.Dir(dir)); err != nil {
			return err
		}
		if err := os.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return ownedDirectory(dir, 0022)
}

func ownedDirectory(path string, forbidden os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || info.Mode().Perm()&forbidden != 0 {
		return fmt.Errorf("unsafe directory ownership or permissions: %s", path)
	}
	return nil
}

func takeLock(path string) (*os.File, error) {
	return lockFile(path, syscall.LOCK_EX)
}

func lockFile(path string, mode int) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, fmt.Errorf("open lock %s: %w", path, err)
	}
	file := os.NewFile(uintptr(fd), path)
	for {
		err = syscall.Flock(fd, mode)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func writeFile(path string, contents io.Reader, mode os.FileMode) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".zmx-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = io.Copy(file, contents)
	if err == nil {
		err = file.Chmod(mode)
	}
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(file.Name(), path)
}

func (i installation) writeState(state versionState) error {
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeFile(i.path("current.json"), strings.NewReader(string(data)+"\n"), 0644)
}

func (i installation) selectVersion(version string) error {
	lock, err := takeLock(i.path(".install.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := i.readState()
	if err != nil {
		return err
	}
	return i.activate(state, version)
}

func (i installation) activate(state versionState, version string) error {
	if version == "" {
		var err error
		version, err = latestVersion()
		if err != nil {
			return err
		}
		if state.Current != "" && compareVersions(state.Current, version) > 0 {
			return fmt.Errorf("default version %s is newer than latest upstream stable %s", state.Current, version)
		}
	}
	if state.Current == version {
		fmt.Printf("Default zmx: %s\n", version)
		return nil
	}
	if !i.hasVersion(version) {
		fmt.Printf("Downloading zmx %s…\n", version)
		if err := i.download(version); err != nil {
			return err
		}
	}
	if err := i.writeState(versionState{Current: version, Previous: state.Current}); err != nil {
		return err
	}
	fmt.Printf("Default zmx for new sessions: %s\n", version)
	return nil
}

func (i installation) rollback() error {
	lock, err := takeLock(i.path(".install.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	state, err := i.readState()
	if err != nil {
		return err
	}
	if state.Previous == "" {
		return errors.New("no previous version to restore")
	}
	return i.activate(state, state.Previous)
}

var httpClient = &http.Client{
	Timeout: 90 * time.Second,
	CheckRedirect: func(request *http.Request, via []*http.Request) error {
		if request.URL.Scheme != "https" || len(via) >= 10 {
			return errors.New("invalid download redirect")
		}
		return nil
	},
}

func fetch(url string) (*http.Response, error) {
	response, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("%s returned HTTP %d", url, response.StatusCode)
	}
	return response, nil
}

func latestVersion() (string, error) {
	response, err := fetch("https://api.github.com/repos/neurosnap/zmx/releases/latest")
	if err != nil {
		return latestVersionFromRedirect(err)
	}
	defer response.Body.Close()
	var release struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&release); err != nil {
		return latestVersionFromRedirect(err)
	}
	return parseReleaseTag(release.Tag)
}

func latestVersionFromRedirect(apiErr error) (string, error) {
	response, err := fetch("https://github.com/neurosnap/zmx/releases/latest")
	if err != nil {
		return "", errors.Join(apiErr, err)
	}
	defer response.Body.Close()
	tag, ok := strings.CutPrefix(response.Request.URL.Path, "/neurosnap/zmx/releases/tag/")
	if !ok || response.Request.URL.Host != "github.com" {
		return "", errors.New("could not resolve the latest stable zmx release")
	}
	return parseReleaseTag(tag)
}

func parseReleaseTag(tag string) (string, error) {
	tag, ok := strings.CutPrefix(tag, "v")
	if !ok || !validVersion(tag) {
		return "", errors.New("could not resolve the latest stable zmx version")
	}
	return tag, nil
}

func (i installation) download(version string) error {
	systems := map[string]string{"darwin": "macos", "linux": "linux"}
	archs := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}
	system, arch := systems[runtime.GOOS], archs[runtime.GOARCH]
	if system == "" || arch == "" {
		return fmt.Errorf("unsupported platform: %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	url := fmt.Sprintf("https://zmx.sh/a/zmx-%s-%s-%s.tar.gz", version, system, arch)
	checksum, err := fetch(url + ".sha256")
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(checksum.Body, 4096))
	checksum.Body.Close()
	if err != nil {
		return err
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return errors.New("empty upstream checksum")
	}
	digest, err := hex.DecodeString(fields[0])
	if err != nil || len(digest) != sha256.Size {
		return errors.New("invalid upstream SHA-256 checksum")
	}

	staging, err := os.MkdirTemp(i.path("versions"), ".download-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	archive, err := os.CreateTemp(i.path("versions"), ".archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	response, err := fetch(url)
	if err != nil {
		return err
	}
	hash := sha256.New()
	const maxDownload = 128 << 20
	size, err := io.Copy(io.MultiWriter(archive, hash), io.LimitReader(response.Body, maxDownload+1))
	response.Body.Close()
	if err != nil {
		return err
	}
	if size > maxDownload || !slices.Equal(hash.Sum(nil), digest) {
		return errors.New("download failed SHA-256 verification")
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	compressed, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer compressed.Close()
	tarball := tar.NewReader(compressed)
	header, err := tarball.Next()
	if err != nil {
		return err
	}
	if (header.Name != "zmx" && header.Name != "./zmx") || header.Typeflag != tar.TypeReg || header.Size <= 0 || header.Size > maxDownload {
		return errors.New("upstream archive does not start with a regular zmx executable")
	}
	if err := writeFile(filepath.Join(staging, "zmx"), tarball, 0755); err != nil {
		return err
	}
	if err := os.Chmod(staging, 0755); err != nil {
		return err
	}
	return os.Rename(staging, i.path("versions", version))
}
