package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

const historyLimit = 256 * 1024

type store struct {
	dir, pipePrefix, owner string
}

type request struct {
	Op   string
	Data []byte
	Size windows.Coord
}

type response struct {
	Error   string
	Session metadata
	History []byte
}

type metadata struct {
	Name   string
	Shell  string
	PID    uint32
	HostID int
}

func openStore() (store, error) {
	dir := os.Getenv("ZMX_DIR")
	if dir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return store{}, err
		}
		dir = filepath.Join(cache, "zmx", "sessions")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return store{}, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return store{}, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return store{}, err
	}
	owner := user.User.Sid.String()
	hash := sha256.Sum256([]byte(owner + "\x00" + strings.ToLower(dir)))
	return store{dir: dir, owner: owner, pipePrefix: fmt.Sprintf(`\\.\pipe\zmx-win-v1-%x-`, hash[:12])}, nil
}

func (s store) pipe(name string) string {
	hash := sha256.Sum256([]byte(strings.ToLower(name)))
	return fmt.Sprintf("%s%x", s.pipePrefix, hash[:16])
}

func (s store) dial(name string, timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(s.pipe(name), &timeout)
}

func (s store) call(name string, req request) (response, error) {
	conn, err := s.dial(name, 250*time.Millisecond)
	if err != nil {
		return response{}, fmt.Errorf("could not connect to %q: %w", name, err)
	}
	defer conn.Close()
	return exchange(conn, req)
}

func exchange(conn net.Conn, req request) (response, error) {
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return response{}, err
	}
	var reply response
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		return response{}, err
	}
	if reply.Error != "" {
		return response{}, errors.New(reply.Error)
	}
	return reply, nil
}

var terminalSequence = regexp.MustCompile("\x1b(?:\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)|[PX^_][^\x1b]*\x1b\\\\|[ -/]*[@-Z\\\\-_])")

func plainHistory(history []byte) []byte {
	return terminalSequence.ReplaceAll(history, nil)
}

func (s store) metadataPath(hostID int) string {
	return filepath.Join(s.dir, strconv.Itoa(hostID)+".json")
}

func (s store) sessions() ([]metadata, error) {
	files, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	var sessions []metadata
	for _, file := range files {
		hostID, err := strconv.Atoi(strings.TrimSuffix(file.Name(), ".json"))
		if err != nil || !strings.HasSuffix(file.Name(), ".json") || file.IsDir() {
			continue
		}
		raw, err := os.ReadFile(s.metadataPath(hostID))
		if err != nil {
			continue
		}
		var session metadata
		if err := json.Unmarshal(raw, &session); err != nil || !validName(session.Name) {
			continue
		}
		reply, err := s.call(session.Name, request{Op: "info"})
		if err == nil && reply.Session.HostID == hostID {
			sessions = append(sessions, reply.Session)
		}
	}
	return sessions, nil
}

type subscriber struct {
	conn net.Conn
	data chan []byte
}

type nativeSession struct {
	info     metadata
	listener net.Listener
	console  *console
	stopOnce sync.Once
	mu       sync.Mutex
	inputMu  sync.Mutex
	history  []byte
	clients  map[*subscriber]struct{}
}

func (s store) serve(name, shell string, explicit []string, size windows.Coord) error {
	listener, err := winio.ListenPipe(s.pipe(name), &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + s.owner + ")",
	})
	if err != nil {
		return err
	}
	defer listener.Close()
	args, env, err := shellCommand(shell, name, explicit)
	if err != nil {
		return err
	}
	terminal, err := startConsole(args, env, size)
	if err != nil {
		return err
	}
	session := &nativeSession{
		info:    metadata{Name: name, Shell: filepath.Base(args[0]), PID: terminal.pid, HostID: os.Getpid()},
		console: terminal, listener: listener, clients: make(map[*subscriber]struct{}),
	}
	go session.pump()
	trace("console %d started", terminal.pid)
	exited := make(chan struct{})
	go func() {
		terminal.wait()
		close(exited)
		session.stop()
	}()
	path := s.metadataPath(session.info.HostID)
	defer func() {
		session.detachAll()
		terminal.close(exited)
		os.Remove(path)
	}()

	data, err := json.Marshal(session.info)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	for {
		conn, err := listener.Accept()
		if errors.Is(err, winio.ErrPipeListenerClosed) || errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		go session.handle(conn)
	}
}

func (s *nativeSession) stop() {
	s.stopOnce.Do(func() { s.listener.Close() })
}

func (s *nativeSession) pump() {
	buffer := make([]byte, 16*1024)
	for {
		n, err := s.console.output.Read(buffer)
		if n > 0 {
			chunk := append([]byte(nil), buffer[:n]...)
			s.mu.Lock()
			s.history = append(s.history, chunk...)
			if extra := len(s.history) - historyLimit; extra > 0 {
				copy(s.history, s.history[extra:])
				s.history = s.history[:historyLimit]
			}
			for client := range s.clients {
				select {
				case client.data <- chunk:
				default:
					delete(s.clients, client)
					close(client.data)
					go client.conn.Close()
				}
			}
			s.mu.Unlock()
		}
		if err != nil {
			trace("console output ended: %v", err)
			return
		}
	}
}

func (s *nativeSession) detachAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for client := range s.clients {
		delete(s.clients, client)
		close(client.data)
		go client.conn.Close()
	}
}

func (s *nativeSession) resize(size windows.Coord) {
	if size.X > 0 && size.Y > 0 {
		_ = windows.ResizePseudoConsole(s.console.pty, size)
	}
}

func (s *nativeSession) handle(conn net.Conn) {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	decoder := json.NewDecoder(conn)
	var req request
	if err := decoder.Decode(&req); err != nil {
		return
	}
	conn.SetReadDeadline(time.Time{})
	encoder := json.NewEncoder(conn)
	reply := response{Session: s.info}
	switch req.Op {
	case "attach":
		trace("client attached")
		s.attach(conn, encoder, decoder, req.Size)
		return
	case "info":
	case "history":
		s.mu.Lock()
		reply.History = append([]byte(nil), s.history...)
		s.mu.Unlock()
	case "send":
		if err := s.writeInput(req.Data); err != nil {
			reply.Error = err.Error()
		}
	case "detach":
		s.detachAll()
	case "kill":
		// Acknowledge before shutting down the registered host and its job.
	default:
		reply.Error = "unknown request"
	}
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = encoder.Encode(reply)
	if req.Op == "kill" && reply.Error == "" {
		s.stop()
	}
}

func (s *nativeSession) writeInput(data []byte) error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return writeAll(s.console.input, data)
}

func (s *nativeSession) attach(conn net.Conn, encoder *json.Encoder, decoder *json.Decoder, size windows.Coord) {
	client := &subscriber{conn: conn, data: make(chan []byte, 32)}
	s.mu.Lock()
	history := append([]byte(nil), s.history...)
	s.clients[client] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, client)
		s.mu.Unlock()
	}()
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := encoder.Encode(response{Session: s.info}); err != nil {
		return
	}
	s.resize(size)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer conn.Close()
		for {
			var req request
			if err := decoder.Decode(&req); err != nil {
				return
			}
			switch req.Op {
			case "input":
				if err := s.writeInput(req.Data); err != nil {
					return
				}
			case "resize":
				s.resize(req.Size)
			}
		}
	}()
	if err := writeAll(conn, history); err != nil {
		return
	}
	for {
		select {
		case <-closed:
			return
		case chunk, ok := <-client.data:
			if !ok {
				return
			}
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := writeAll(conn, chunk); err != nil {
				return
			}
		}
	}
}

func writeAll(dst io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := dst.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}
