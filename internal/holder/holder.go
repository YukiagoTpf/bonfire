// Package holder owns one running agent process across daemon restarts.
package holder

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/holder/discovery"
	"github.com/YukiagoTpf/bonfire/internal/holder/protocol"
	"github.com/YukiagoTpf/bonfire/internal/holder/security"
	"github.com/YukiagoTpf/bonfire/internal/holder/spool"
	"github.com/YukiagoTpf/bonfire/internal/sysproc"
)

const (
	recordsName           = "records.log"
	defaultReplayBatch    = 256 << 10
	defaultOrphanTimeout  = 24 * time.Hour
	defaultTerminateGrace = 5 * time.Second
)

type Config struct {
	HolderID         string
	SessionDir       string
	RunDir           string
	WorkingDir       string
	Command          []string
	Env              []string
	OrphanTimeout    time.Duration
	TerminateGrace   time.Duration
	CompactThreshold int64
	ReplayBatchBytes int
	Logger           *slog.Logger
}

type shutdown struct {
	reason string
	err    error
}

type server struct {
	config        Config
	logger        *slog.Logger
	metadata      discovery.Metadata
	metadataPath  string
	socketPath    string
	listener      net.Listener
	store         *spool.Store
	agent         *exec.Cmd
	agentInput    io.WriteCloser
	inputMu       sync.Mutex
	inputClosed   bool
	clients       clientManager
	acceptWG      sync.WaitGroup
	clientWG      sync.WaitGroup
	captureWG     sync.WaitGroup
	agentDone     chan struct{}
	finalSeq      atomic.Uint64
	terminateOnce sync.Once
	fatalMu       sync.Mutex
	fatalErr      error
	stopOnce      sync.Once
	stop          chan shutdown
}

type clientManager struct {
	mu      sync.Mutex
	nextID  uint64
	current *connectedClient
}

type connectedClient struct {
	id          uint64
	conn        net.Conn
	highestSent atomic.Uint64
}

func NewID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

func Run(ctx context.Context, config Config) error {
	if err := normalizeConfig(&config); err != nil {
		return err
	}
	if err := security.MkdirAll(config.SessionDir); err != nil {
		return err
	}
	if err := security.MkdirAll(config.RunDir); err != nil {
		return err
	}

	s := &server{
		config:       config,
		logger:       config.Logger,
		metadataPath: discovery.Path(config.SessionDir),
		socketPath:   filepath.Join(config.RunDir, config.HolderID+".sock"),
		agentDone:    make(chan struct{}),
		stop:         make(chan shutdown, 1),
	}
	spoolPath := filepath.Join(config.SessionDir, recordsName)
	if _, err := os.Stat(spoolPath); err == nil {
		return fmt.Errorf("%s already exists; recover it before starting another holder", spoolPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	listener, err := listenLocal(s.socketPath)
	if err != nil {
		return err
	}
	s.listener = listener
	defer listener.Close()

	s.store, err = spool.OpenNew(spoolPath, config.CompactThreshold)
	if err != nil {
		_ = os.Remove(s.socketPath)
		return err
	}
	if err := s.startAgent(); err != nil {
		_ = s.store.Remove()
		_ = os.Remove(s.socketPath)
		return err
	}
	s.metadata = discovery.Metadata{
		HolderID:        config.HolderID,
		PID:             os.Getpid(),
		AgentPID:        s.agent.Process.Pid,
		Socket:          s.socketPath,
		HolderVersion:   protocol.HolderVersion,
		ProtocolVersion: protocol.Version,
		StartedAt:       time.Now().UTC(),
		Status:          discovery.StatusRunning,
		Config: discovery.StartConfig{
			Command:       append([]string(nil), config.Command...),
			WorkingDir:    config.WorkingDir,
			OrphanTimeout: config.OrphanTimeout,
		},
	}
	if err := discovery.Write(s.metadataPath, s.metadata); err != nil {
		_ = s.agent.Process.Kill()
		s.captureWG.Wait()
		_ = s.agent.Wait()
		_ = s.store.Remove()
		_ = os.Remove(s.socketPath)
		return err
	}

	s.logger.Info("holder ready", "holder_id", config.HolderID, "pid", os.Getpid(), "agent_pid", s.agent.Process.Pid)
	s.acceptWG.Add(1)
	go s.acceptConnections()
	go s.waitAgent()
	go func() {
		<-ctx.Done()
		s.setFatal(ctx.Err())
		s.forceTerminate()
	}()

	result := <-s.stop
	_ = s.listener.Close()
	s.acceptWG.Wait()
	s.clients.closeCurrent()
	s.clientWG.Wait()
	s.closeInput()

	switch result.reason {
	case "acked":
		if err := s.store.Remove(); err != nil {
			s.logger.Error("remove holder spool", "err", err)
		}
		_ = os.Remove(s.socketPath)
		_ = os.Remove(s.metadataPath)
		s.logger.Info("final holder frame acknowledged")
	case "orphan-timeout":
		_ = s.store.Close()
		_ = os.Remove(s.socketPath)
		s.metadata.PID = 0
		s.metadata.AgentPID = 0
		s.metadata.Status = discovery.StatusCompletedUnacked
		if err := discovery.Write(s.metadataPath, s.metadata); err != nil {
			return err
		}
		s.logger.Warn("holder timed out without an acknowledgement; spool retained", "path", spoolPath)
	default:
		_ = s.store.Close()
		_ = os.Remove(s.socketPath)
		s.logger.Error("holder stopped", "err", result.err)
	}
	return result.err
}

func normalizeConfig(config *Config) error {
	switch {
	case config.HolderID == "":
		return errors.New("holder ID is required")
	case config.SessionDir == "":
		return errors.New("session directory is required")
	case config.RunDir == "":
		return errors.New("run directory is required")
	case config.WorkingDir == "":
		return errors.New("working directory is required")
	case len(config.Command) == 0:
		return errors.New("agent command is required")
	}
	var err error
	if config.SessionDir, err = filepath.Abs(config.SessionDir); err != nil {
		return err
	}
	if config.RunDir, err = filepath.Abs(config.RunDir); err != nil {
		return err
	}
	if config.WorkingDir, err = filepath.Abs(config.WorkingDir); err != nil {
		return err
	}
	if config.OrphanTimeout <= 0 {
		config.OrphanTimeout = defaultOrphanTimeout
	}
	if config.TerminateGrace <= 0 {
		config.TerminateGrace = defaultTerminateGrace
	}
	if config.ReplayBatchBytes <= 0 {
		config.ReplayBatchBytes = defaultReplayBatch
	}
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	return nil
}

func listenLocal(socketPath string) (net.Listener, error) {
	if len(socketPath) >= 100 {
		return nil, fmt.Errorf("holder socket path is too long: %s", socketPath)
	}
	if _, err := os.Stat(socketPath); err == nil {
		conn, dialErr := net.DialTimeout("unix", socketPath, 200*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return nil, fmt.Errorf("holder socket is already active: %s", socketPath)
		}
		if err := os.Remove(socketPath); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, err
	}
	if err := security.RestrictFile(socketPath); err != nil {
		_ = listener.Close()
		_ = os.Remove(socketPath)
		return nil, err
	}
	return listener, nil
}

func (s *server) startAgent() error {
	s.agent = exec.Command(s.config.Command[0], s.config.Command[1:]...)
	sysproc.HideWindow(s.agent)
	s.agent.Dir = s.config.WorkingDir
	environment := s.config.Env
	if environment == nil {
		environment = os.Environ()
	}
	s.agent.Env = cleanAgentEnv(environment)
	stdout, err := s.agent.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := s.agent.StderrPipe()
	if err != nil {
		return err
	}
	s.agentInput, err = s.agent.StdinPipe()
	if err != nil {
		return err
	}
	if err := s.agent.Start(); err != nil {
		return err
	}
	s.captureWG.Add(2)
	go s.capture("stdout", stdout)
	go s.capture("stderr", stderr)
	return nil
}

func (s *server) capture(stream string, reader io.Reader) {
	defer s.captureWG.Done()
	buf := make([]byte, 32<<10)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			data := append([]byte(nil), buf[:n]...)
			if _, appendErr := s.store.Append(protocol.Record{Stream: stream, Data: data}); appendErr != nil {
				s.setFatal(appendErr)
				s.forceTerminate()
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				s.logger.Warn("read agent output", "stream", stream, "err", err)
			}
			return
		}
	}
}

// waitAgent deliberately waits for both pipe readers before Cmd.Wait. Wait
// closes StdoutPipe and StderrPipe; reversing this order can lose the last pipe
// buffers when the agent exits.
func (s *server) waitAgent() {
	s.captureWG.Wait()
	err := s.agent.Wait()
	code := 0
	errText := ""
	if err != nil {
		errText = err.Error()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}
	payload, marshalErr := json.Marshal(protocol.ExitPayload{Code: code, Error: errText})
	if marshalErr != nil {
		s.finish(shutdown{reason: "fatal", err: marshalErr})
		return
	}
	record, appendErr := s.store.Append(protocol.Record{Stream: "exit", Data: payload})
	if appendErr != nil {
		s.finish(shutdown{reason: "fatal", err: appendErr})
		return
	}
	s.finalSeq.Store(record.Seq)
	close(s.agentDone)
	if fatal := s.fatal(); fatal != nil {
		s.finish(shutdown{reason: "fatal", err: fatal})
		return
	}
	_, _, acked := s.store.Bounds()
	if acked >= record.Seq {
		s.finish(shutdown{reason: "acked"})
		return
	}
	s.logger.Info("agent exited", "code", code, "final_seq", record.Seq)
	time.AfterFunc(s.config.OrphanTimeout, func() {
		s.finish(shutdown{reason: "orphan-timeout"})
	})
}

func (s *server) acceptConnections() {
	defer s.acceptWG.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		client := s.clients.replace(conn)
		s.clientWG.Add(1)
		go s.serveClient(client)
	}
}

func (s *server) serveClient(client *connectedClient) {
	var readerDone chan struct{}
	defer func() {
		_ = client.conn.Close()
		if readerDone != nil {
			<-readerDone
		}
		s.clients.remove(client.id)
		s.clientWG.Done()
	}()
	oldest, newest, _ := s.store.Bounds()
	encoder := json.NewEncoder(client.conn)
	decoder := json.NewDecoder(client.conn)
	if err := encoder.Encode(protocol.Greeting{
		Type:            "greeting",
		ProtocolVersion: protocol.Version,
		HolderVersion:   protocol.HolderVersion,
		HolderID:        s.config.HolderID,
		PID:             os.Getpid(),
		OldestSeq:       oldest,
		NewestSeq:       newest,
	}); err != nil {
		return
	}
	_ = client.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello protocol.ClientMessage
	if err := decoder.Decode(&hello); err != nil {
		return
	}
	if hello.Type != "hello" || hello.ProtocolVersion != protocol.Version {
		return
	}
	if hello.LastSeq > newest || hello.LastSeq+1 < oldest {
		s.logger.Warn("client requested an unavailable replay point", "last_seq", hello.LastSeq, "oldest", oldest, "newest", newest)
		return
	}
	if err := s.store.Ack(hello.LastSeq); err != nil {
		return
	}
	client.highestSent.Store(hello.LastSeq)
	if final := s.finalSeq.Load(); final > 0 && hello.LastSeq >= final {
		s.finish(shutdown{reason: "acked"})
		return
	}
	_ = client.conn.SetReadDeadline(time.Time{})

	readerDone = make(chan struct{})
	go func() {
		defer close(readerDone)
		s.readClient(client, decoder)
	}()
	cursor := hello.LastSeq
	for s.clients.isCurrent(client.id) {
		records, err := s.store.ReadAfter(cursor, s.config.ReplayBatchBytes)
		if err != nil {
			s.setFatal(err)
			s.forceTerminate()
			return
		}
		if len(records) == 0 {
			select {
			case <-s.store.Notify():
			case <-readerDone:
				return
			case <-time.After(100 * time.Millisecond):
			}
			continue
		}
		for _, record := range records {
			if !s.clients.isCurrent(client.id) {
				return
			}
			if err := encoder.Encode(record); err != nil {
				return
			}
			cursor = record.Seq
			client.highestSent.Store(cursor)
		}
	}
}

func (s *server) readClient(client *connectedClient, decoder *json.Decoder) {
	for s.clients.isCurrent(client.id) {
		var message protocol.ClientMessage
		if err := decoder.Decode(&message); err != nil {
			return
		}
		if !s.clients.isCurrent(client.id) {
			return
		}
		switch message.Type {
		case "ack":
			if message.Seq > client.highestSent.Load() {
				return
			}
			if err := s.store.Ack(message.Seq); err != nil {
				return
			}
			if final := s.finalSeq.Load(); final > 0 && message.Seq >= final {
				s.finish(shutdown{reason: "acked"})
				return
			}
		case "input":
			if err := s.writeInput(message.Data); err != nil {
				return
			}
		case "close_stdin":
			s.closeInput()
		case "terminate":
			if message.Force {
				s.forceTerminate()
			} else {
				grace := time.Duration(message.GraceMillis) * time.Millisecond
				if grace <= 0 || grace > s.config.TerminateGrace {
					grace = s.config.TerminateGrace
				}
				s.gracefulTerminate(grace)
			}
		default:
			return
		}
	}
}

func (s *server) writeInput(data []byte) error {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if s.inputClosed {
		return errors.New("agent stdin is closed")
	}
	_, err := s.agentInput.Write(data)
	return err
}

func (s *server) closeInput() {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	if s.inputClosed || s.agentInput == nil {
		return
	}
	s.inputClosed = true
	_ = s.agentInput.Close()
}

func (s *server) gracefulTerminate(grace time.Duration) {
	s.terminateOnce.Do(func() {
		s.closeInput()
		go func() {
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-s.agentDone:
			case <-timer.C:
				s.forceTerminate()
			}
		}()
	})
}

func (s *server) forceTerminate() {
	if s.agent != nil && s.agent.Process != nil {
		_ = s.agent.Process.Kill()
	}
}

func (s *server) setFatal(err error) {
	if err == nil {
		return
	}
	s.fatalMu.Lock()
	defer s.fatalMu.Unlock()
	if s.fatalErr == nil {
		s.fatalErr = err
	}
}

func (s *server) fatal() error {
	s.fatalMu.Lock()
	defer s.fatalMu.Unlock()
	return s.fatalErr
}

func (s *server) finish(result shutdown) {
	s.stopOnce.Do(func() { s.stop <- result })
}

func (m *clientManager) replace(conn net.Conn) *connectedClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		_ = m.current.conn.Close()
	}
	m.nextID++
	m.current = &connectedClient{id: m.nextID, conn: conn}
	return m.current
}

func (m *clientManager) isCurrent(id uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current != nil && m.current.id == id
}

func (m *clientManager) remove(id uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil && m.current.id == id {
		m.current = nil
	}
}

func (m *clientManager) closeCurrent() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		_ = m.current.conn.Close()
		m.current = nil
	}
}

func cleanAgentEnv(environment []string) []string {
	clean := make([]string, 0, len(environment))
	for _, item := range environment {
		name, _, _ := strings.Cut(item, "=")
		if name == "CLAUDECODE" || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "HERDR_") || strings.HasPrefix(name, "BONFIRE_HOLDER_") {
			continue
		}
		clean = append(clean, item)
	}
	return clean
}
