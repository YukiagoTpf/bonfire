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
	defaultPipeDrain      = 2 * time.Second
	defaultInputQueue     = 8 << 20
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
	PipeDrainTimeout time.Duration
	CompactThreshold int64
	ReplayBatchBytes int
	// InputQueueBytes bounds accepted-but-not-yet-written stdin. Overflow is
	// reported as a stderr frame so the reader stays responsive to terminate.
	InputQueueBytes int
	LogPath         string
	Logger          *slog.Logger
}

type shutdown struct {
	reason string
	err    error
}

type server struct {
	config          Config
	logger          *slog.Logger
	metadata        discovery.Metadata
	metadataPath    string
	socketPath      string
	listener        net.Listener
	store           *spool.Store
	agent           *exec.Cmd
	agentInput      *os.File
	agentOutputs    []*os.File
	agentProcess    agentProcessController
	inputStateMu    sync.Mutex
	inputClosed     bool
	input           *inputQueue
	outputMu        sync.Mutex
	clients         clientManager
	acceptWG        sync.WaitGroup
	clientWG        sync.WaitGroup
	inputWG         sync.WaitGroup
	captureWG       sync.WaitGroup
	captureDone     chan struct{}
	agentDone       chan struct{}
	finalSeq        atomic.Uint64
	terminateOnce   sync.Once
	fatalMu         sync.Mutex
	fatalErr        error
	stopOnce        sync.Once
	stop            chan shutdown
	orphanMu        sync.Mutex
	orphanTimer     *time.Timer
	agentExited     bool
	daemonConnected bool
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
	attached    bool
}

type agentProcessController interface {
	ForceKill() error
	Close() error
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
		captureDone:  make(chan struct{}),
		agentDone:    make(chan struct{}),
		stop:         make(chan shutdown, 1),
		input:        newInputQueue(config.InputQueueBytes),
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
		s.stopAgentAfterStartupFailure()
		_ = s.store.Remove()
		_ = os.Remove(s.socketPath)
		return err
	}

	s.logger.Info("holder ready", "holder_id", config.HolderID, "pid", os.Getpid(), "agent_pid", s.agent.Process.Pid)
	s.inputWG.Add(1)
	go func() {
		defer s.inputWG.Done()
		s.writeInputQueue()
	}()
	s.acceptWG.Add(1)
	go s.acceptConnections()
	go s.waitAgent()
	go func() {
		<-ctx.Done()
		s.setFatal(ctx.Err())
		select {
		case <-s.agentDone:
			s.finish(shutdown{reason: "fatal", err: ctx.Err()})
		default:
			s.forceTerminate()
		}
	}()

	result := <-s.stop
	s.stopOrphanTimer()
	_ = s.listener.Close()
	s.acceptWG.Wait()
	s.clients.closeCurrent()
	s.clientWG.Wait()
	s.closeInput()
	s.input.Stop()
	s.inputWG.Wait()

	switch result.reason {
	case "acked":
		s.cleanupAcknowledgedFiles()
	case "orphan-timeout":
		_ = s.store.Close()
		_ = os.Remove(s.socketPath)
		s.metadata.PID = 0
		s.metadata.AgentPID = 0
		s.metadata.Status = discovery.StatusCompletedUnacked
		s.metadata.EndedAt = time.Now().UTC()
		if err := discovery.Write(s.metadataPath, s.metadata); err != nil {
			return err
		}
		s.logger.Warn("holder timed out without an acknowledgement; spool retained", "path", spoolPath)
	default:
		_ = s.store.Close()
		_ = os.Remove(s.socketPath)
		s.metadata.PID = 0
		s.metadata.AgentPID = 0
		s.metadata.Status = discovery.StatusTerminated
		s.metadata.EndedAt = time.Now().UTC()
		if result.err != nil {
			s.metadata.Error = result.err.Error()
		}
		if err := discovery.Write(s.metadataPath, s.metadata); err != nil {
			return errors.Join(result.err, err)
		}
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
	if config.LogPath != "" {
		if config.LogPath, err = filepath.Abs(config.LogPath); err != nil {
			return err
		}
	}
	if config.OrphanTimeout <= 0 {
		config.OrphanTimeout = defaultOrphanTimeout
	}
	if config.TerminateGrace <= 0 {
		config.TerminateGrace = defaultTerminateGrace
	}
	if config.PipeDrainTimeout <= 0 {
		config.PipeDrainTimeout = defaultPipeDrain
	}
	if config.ReplayBatchBytes <= 0 {
		config.ReplayBatchBytes = defaultReplayBatch
	}
	if config.InputQueueBytes <= 0 {
		config.InputQueueBytes = defaultInputQueue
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
	stdinReader, stdinWriter, err := os.Pipe()
	if err != nil {
		return err
	}
	stdoutReader, stdoutWriter, err := os.Pipe()
	if err != nil {
		stdinReader.Close()
		stdinWriter.Close()
		return err
	}
	stderrReader, stderrWriter, err := os.Pipe()
	if err != nil {
		stdinReader.Close()
		stdinWriter.Close()
		stdoutReader.Close()
		stdoutWriter.Close()
		return err
	}
	closeAll := func() {
		stdinReader.Close()
		stdinWriter.Close()
		stdoutReader.Close()
		stdoutWriter.Close()
		stderrReader.Close()
		stderrWriter.Close()
	}

	s.agent = exec.Command(s.config.Command[0], s.config.Command[1:]...)
	sysproc.HideWindow(s.agent)
	configureAgentProcess(s.agent)
	s.agent.Dir = s.config.WorkingDir
	environment := s.config.Env
	if environment == nil {
		environment = os.Environ()
	}
	s.agent.Env = append([]string(nil), environment...)
	s.agent.Stdin = stdinReader
	s.agent.Stdout = stdoutWriter
	s.agent.Stderr = stderrWriter
	if err := s.agent.Start(); err != nil {
		closeAll()
		return err
	}
	stdinReader.Close()
	stdoutWriter.Close()
	stderrWriter.Close()
	s.agentInput = stdinWriter
	s.agentOutputs = []*os.File{stdoutReader, stderrReader}
	s.agentProcess, err = attachAgentProcess(s.agent)
	if err != nil {
		_ = s.agent.Process.Kill()
		closeAll()
		_ = s.agent.Wait()
		return fmt.Errorf("contain agent process tree: %w", err)
	}
	s.captureWG.Add(2)
	go s.capture("stdout", stdoutReader)
	go s.capture("stderr", stderrReader)
	go func() {
		s.captureWG.Wait()
		close(s.captureDone)
	}()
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

// waitAgent reaps the direct process while pipe readers run concurrently. A
// descendant may inherit an output pipe, so a bounded drain prevents it from
// delaying the final exit record without killing normal background children.
func (s *server) waitAgent() {
	err := s.agent.Wait()
	s.closeInput()
	s.waitForCapture()
	if s.agentProcess != nil {
		_ = s.agentProcess.Close()
	}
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
	s.outputMu.Lock()
	record, appendErr := s.store.Append(protocol.Record{Stream: "exit", Data: payload})
	if appendErr != nil {
		s.outputMu.Unlock()
		s.finish(shutdown{reason: "fatal", err: appendErr})
		return
	}
	s.finalSeq.Store(record.Seq)
	s.outputMu.Unlock()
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
	s.markAgentExited()
}

func (s *server) waitForCapture() {
	timer := time.NewTimer(s.config.PipeDrainTimeout)
	defer timer.Stop()
	select {
	case <-s.captureDone:
		return
	case <-timer.C:
		for _, output := range s.agentOutputs {
			_ = output.Close()
		}
		<-s.captureDone
	}
}

func (s *server) stopAgentAfterStartupFailure() {
	s.forceTerminate()
	_ = s.agent.Wait()
	if s.agentProcess != nil {
		_ = s.agentProcess.Close()
	}
	s.closeInput()
	s.waitForCapture()
}

func (s *server) acceptConnections() {
	defer s.acceptWG.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		client, replacedAttached := s.clients.replace(conn)
		if replacedAttached {
			s.clientDisconnected()
		}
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
		if s.clients.remove(client.id) {
			s.clientDisconnected()
		}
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
		Capabilities:    protocol.SupportedCapabilities(),
	}); err != nil {
		return
	}
	_ = client.conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello protocol.ClientMessage
	if err := decoder.Decode(&hello); err != nil {
		return
	}
	if hello.Type != "hello" || !protocol.Compatible(hello.ProtocolVersion) {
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
	if s.clients.attach(client.id) {
		s.clientConnected()
	}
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
			if err := encodeRecord(client, encoder, record); err != nil {
				return
			}
			cursor = record.Seq
		}
	}
}

func encodeRecord(client *connectedClient, encoder *json.Encoder, record protocol.Record) error {
	client.highestSent.Store(record.Seq)
	return encoder.Encode(record)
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
			if err := s.input.PushData(message.Data); err != nil {
				s.appendErrorFrame("holder: input rejected: " + err.Error() + "\n")
			}
		case "close_stdin":
			if err := s.input.PushClose(); err != nil {
				s.appendErrorFrame("holder: close_stdin rejected: " + err.Error() + "\n")
			}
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
			s.appendErrorFrame("holder: unsupported client message: " + message.Type + "\n")
		}
	}
}

func (s *server) writeInputQueue() {
	for {
		item, ok := s.input.Pop()
		if !ok {
			return
		}
		if item.close {
			s.closeInput()
		} else if err := s.writeInput(item.data); err != nil {
			s.appendErrorFrame("holder: agent stdin is closed: " + err.Error() + "\n")
		}
		s.input.Done(item)
	}
}

func (s *server) writeInput(data []byte) error {
	s.inputStateMu.Lock()
	if s.inputClosed {
		s.inputStateMu.Unlock()
		return errors.New("agent stdin is closed")
	}
	input := s.agentInput
	s.inputStateMu.Unlock()
	_, err := input.Write(data)
	return err
}

func (s *server) closeInput() {
	s.inputStateMu.Lock()
	defer s.inputStateMu.Unlock()
	if s.inputClosed || s.agentInput == nil {
		return
	}
	s.inputClosed = true
	_ = s.agentInput.Close()
}

func (s *server) appendErrorFrame(message string) {
	s.outputMu.Lock()
	defer s.outputMu.Unlock()
	if s.finalSeq.Load() != 0 {
		return
	}
	if _, err := s.store.Append(protocol.Record{Stream: "stderr", Data: []byte(message)}); err != nil {
		s.setFatal(err)
		s.forceTerminate()
	}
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
	if s.agentProcess != nil {
		_ = s.agentProcess.ForceKill()
	} else if s.agent != nil && s.agent.Process != nil {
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

func (m *clientManager) replace(conn net.Conn) (*connectedClient, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	replacedAttached := false
	if m.current != nil {
		replacedAttached = m.current.attached
		_ = m.current.conn.Close()
	}
	m.nextID++
	m.current = &connectedClient{id: m.nextID, conn: conn}
	return m.current, replacedAttached
}

func (m *clientManager) isCurrent(id uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current != nil && m.current.id == id
}

func (m *clientManager) attach(id uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil || m.current.id != id || m.current.attached {
		return false
	}
	m.current.attached = true
	return true
}

func (m *clientManager) remove(id uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil && m.current.id == id {
		attached := m.current.attached
		m.current = nil
		return attached
	}
	return false
}

func (m *clientManager) closeCurrent() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		_ = m.current.conn.Close()
		m.current = nil
	}
}

func (s *server) clientConnected() {
	s.orphanMu.Lock()
	defer s.orphanMu.Unlock()
	s.daemonConnected = true
	if s.orphanTimer != nil {
		s.orphanTimer.Stop()
		s.orphanTimer = nil
	}
}

func (s *server) clientDisconnected() {
	s.orphanMu.Lock()
	defer s.orphanMu.Unlock()
	s.daemonConnected = false
	if s.agentExited {
		s.startOrphanTimerLocked()
	}
}

func (s *server) markAgentExited() {
	s.orphanMu.Lock()
	defer s.orphanMu.Unlock()
	s.agentExited = true
	if !s.daemonConnected {
		s.startOrphanTimerLocked()
	}
}

func (s *server) startOrphanTimerLocked() {
	if s.orphanTimer != nil {
		s.orphanTimer.Stop()
	}
	s.orphanTimer = time.AfterFunc(s.config.OrphanTimeout, func() {
		s.finish(shutdown{reason: "orphan-timeout"})
	})
}

func (s *server) stopOrphanTimer() {
	s.orphanMu.Lock()
	defer s.orphanMu.Unlock()
	if s.orphanTimer != nil {
		s.orphanTimer.Stop()
		s.orphanTimer = nil
	}
}

func (s *server) cleanupAcknowledgedFiles() {
	metadata, err := discovery.Load(s.metadataPath)
	owned := err == nil && metadata.HolderID == s.config.HolderID
	if owned {
		claimedMetadataPath := s.metadataPath + "." + s.config.HolderID + ".done"
		if err := os.Rename(s.metadataPath, claimedMetadataPath); err != nil {
			owned = false
		} else if claimed, err := discovery.Load(claimedMetadataPath); err != nil || claimed.HolderID != s.config.HolderID {
			owned = false
			if _, statErr := os.Stat(s.metadataPath); errors.Is(statErr, os.ErrNotExist) {
				_ = os.Rename(claimedMetadataPath, s.metadataPath)
			}
		} else {
			defer os.Remove(claimedMetadataPath)
		}
	}
	if owned {
		if err := s.store.Remove(); err != nil {
			s.logger.Error("remove holder spool", "err", err)
		}
	} else {
		_ = s.store.Close()
	}
	_ = os.Remove(s.socketPath)
	if s.config.LogPath != "" {
		target, err := os.Stat(s.config.LogPath)
		if err == nil {
			for _, output := range []*os.File{os.Stdout, os.Stderr} {
				if info, statErr := output.Stat(); statErr == nil && os.SameFile(info, target) {
					_ = output.Close()
				}
			}
		}
		_ = os.Remove(s.config.LogPath)
	}
}

var (
	errInputQueueFull = errors.New("holder input queue is full")
	errInputClosed    = errors.New("agent stdin is closing or closed")
)

type inputItem struct {
	data  []byte
	close bool
}

type inputQueue struct {
	mu           sync.Mutex
	pending      []inputItem
	queuedBytes  int
	maxBytes     int
	wake         chan struct{}
	stopped      bool
	stdinClosing bool
}

func newInputQueue(maxBytes int) *inputQueue {
	return &inputQueue{maxBytes: maxBytes, wake: make(chan struct{}, 1)}
}

func (queue *inputQueue) PushData(data []byte) error {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped || queue.stdinClosing {
		return errInputClosed
	}
	if len(data) > queue.maxBytes-queue.queuedBytes {
		return errInputQueueFull
	}
	copyData := append([]byte(nil), data...)
	queue.pending = append(queue.pending, inputItem{data: copyData})
	queue.queuedBytes += len(copyData)
	queue.notify()
	return nil
}

func (queue *inputQueue) PushClose() error {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped || queue.stdinClosing {
		return errInputClosed
	}
	queue.stdinClosing = true
	queue.pending = append(queue.pending, inputItem{close: true})
	queue.notify()
	return nil
}

func (queue *inputQueue) notify() {
	select {
	case queue.wake <- struct{}{}:
	default:
	}
}

func (queue *inputQueue) Pop() (inputItem, bool) {
	for {
		queue.mu.Lock()
		if len(queue.pending) > 0 {
			item := queue.pending[0]
			queue.pending[0] = inputItem{}
			queue.pending = queue.pending[1:]
			queue.mu.Unlock()
			return item, true
		}
		if queue.stopped {
			queue.mu.Unlock()
			return inputItem{}, false
		}
		wake := queue.wake
		queue.mu.Unlock()
		<-wake
	}
}

func (queue *inputQueue) Done(item inputItem) {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.queuedBytes -= len(item.data)
	if queue.queuedBytes < 0 {
		panic("holder input queue byte count underflow")
	}
}

func (queue *inputQueue) Stop() {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.stopped = true
	queue.notify()
}
