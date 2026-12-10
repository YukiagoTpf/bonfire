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
	recordsName           = discovery.SpoolName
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
	// InputQueueBytes bounds accepted-but-not-yet-written stdin, including a
	// fixed per-message overhead. An input that does not fit is refused as a
	// whole; later ones are taken as usual (each input is whole messages,
	// runtime.Transport.Write).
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
	mu         sync.Mutex
	nextID     uint64
	promotedID uint64
	current    *connectedClient
	candidates map[uint64]net.Conn
	// undelivered are holder errors from while no client was attached,
	// for the next one that takes them (input_result).
	undelivered []protocol.HolderError
}

// maxUndeliveredErrors bounds undelivered; the oldest go first.
const maxUndeliveredErrors = 32

type connectedClient struct {
	id          uint64
	conn        net.Conn
	writeMu     sync.Mutex
	highestSent atomic.Uint64
	attached    bool
	inputResult bool

	// control holds answers (write_accepted, holder_error) for serveClient
	// to write between records: readClient never writes the socket, so a
	// daemon slow to read cannot keep it from acks and terminate.
	controlMu   sync.Mutex
	control     []any
	controlWake chan struct{}
}

// maxQueuedControl bounds the answers waiting for serveClient. A client
// only has as many as it has Write calls waiting, so going past it means
// the client does not read; it is dropped.
const maxQueuedControl = 4096

// queueControl queues an answer for serveClient; false if too many wait.
func (client *connectedClient) queueControl(message any) bool {
	client.controlMu.Lock()
	if len(client.control) >= maxQueuedControl {
		client.controlMu.Unlock()
		return false
	}
	client.control = append(client.control, message)
	client.controlMu.Unlock()
	select {
	case client.controlWake <- struct{}{}:
	default:
	}
	return true
}

// flushControl writes the queued answers. Those it could not write stay
// queued, for clientManager.remove to pass on.
func (client *connectedClient) flushControl(encoder *json.Encoder) error {
	client.controlMu.Lock()
	queued := client.control
	client.control = nil
	client.controlMu.Unlock()
	for i, message := range queued {
		if err := client.encode(encoder, message); err != nil {
			client.controlMu.Lock()
			client.control = append(queued[i:len(queued):len(queued)], client.control...)
			client.controlMu.Unlock()
			return err
		}
	}
	return nil
}

// takeControl empties the queue of a connection that has ended.
func (client *connectedClient) takeControl() []any {
	client.controlMu.Lock()
	defer client.controlMu.Unlock()
	queued := client.control
	client.control = nil
	return queued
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
	agentPID := s.agent.Process.Pid
	s.metadata = discovery.Metadata{
		HolderID:         config.HolderID,
		PID:              os.Getpid(),
		AgentPID:         agentPID,
		Socket:           s.socketPath,
		HolderVersion:    protocol.HolderVersion,
		ProtocolVersion:  protocol.Version,
		StartedAt:        time.Now().UTC(),
		ProcessStartedAt: discovery.ProcessStartedAt(os.Getpid()),
		ProcessStartID:   discovery.ProcessStartID(os.Getpid()),
		// The agent is our child and waitAgent has not reaped it yet, so
		// its pid still names it here, even if it already exited.
		AgentProcessStartedAt: discovery.ProcessStartedAt(agentPID),
		AgentProcessStartID:   discovery.ProcessStartID(agentPID),
		Executable:            currentExecutable(),
		Status:                discovery.StatusRunning,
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
		s.metadata.ClearAgent()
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
		s.metadata.ClearAgent()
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

func currentExecutable() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved
	}
	return path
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
// After the timeout the holder closes its read ends, so later descendant writes
// fail with EPIPE instead of continuing to work as they would on a terminal TTY.
func (s *server) waitAgent() {
	err := s.agent.Wait()
	// Reaped: the pid may be handed out again, so ForceKill must not signal
	// it or its group from now on (R6 low 3).
	if s.agentProcess != nil {
		_ = s.agentProcess.Close()
	}
	s.closeInput()
	s.waitForCapture()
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
		client := s.clients.candidate(conn)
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
		attached, stderr := s.clients.remove(client)
		if attached {
			s.clientDisconnected()
		}
		s.writeHolderErrorsToStderr(stderr)
		s.clientWG.Done()
	}()
	oldest, newest, _ := s.store.Bounds()
	encoder := json.NewEncoder(client.conn)
	decoder := json.NewDecoder(client.conn)
	if err := client.encode(encoder, protocol.Greeting{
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
	client.inputResult = protocol.HasCapability(hello.Capabilities, "input_result")
	if hello.LastSeq > newest || hello.LastSeq+1 < oldest {
		s.logger.Warn("client requested an unavailable replay point", "last_seq", hello.LastSeq, "oldest", oldest, "newest", newest)
		return
	}
	client.highestSent.Store(hello.LastSeq)
	promoted, replacedAttached := s.clients.promote(client, func() error { return s.store.Ack(hello.LastSeq) })
	if !promoted {
		return
	}
	if replacedAttached {
		s.clientDisconnected()
	}
	if attached, stderr := s.clients.attach(client.id); attached {
		s.clientConnected()
		s.writeHolderErrorsToStderr(stderr)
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
		// Whatever ended the reading ends the connection, also for a
		// serveClient blocked writing to it.
		_ = client.conn.Close()
	}()
	// This goroutine is the only one writing the socket from here on:
	// records, and between them the answers readClient queued.
	cursor := hello.LastSeq
	for s.clients.isCurrent(client.id) {
		if err := client.flushControl(encoder); err != nil {
			return
		}
		records, err := s.store.ReadAfter(cursor, s.config.ReplayBatchBytes)
		if err != nil {
			s.setFatal(err)
			s.forceTerminate()
			return
		}
		if len(records) == 0 {
			select {
			case <-s.store.Notify():
			case <-client.controlWake:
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
			if err := client.flushControl(encoder); err != nil {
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
	client.writeMu.Lock()
	defer client.writeMu.Unlock()
	client.highestSent.Store(record.Seq)
	return encoder.Encode(record)
}

func (client *connectedClient) encode(encoder *json.Encoder, value any) error {
	client.writeMu.Lock()
	defer client.writeMu.Unlock()
	return encoder.Encode(value)
}

// readClient handles what the client sends. It must not write the socket:
// answers go through queueControl, so it keeps reading acks and terminate
// while serveClient waits on a daemon that is slow to read.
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
			// write_accepted is queued while PushData still holds the input
			// queue, before the writer can take the input: a failure to
			// write it to stdin cannot reach the client before its answer.
			answered := true
			err := s.input.PushData(message.Data, client.id, message.WriteID, func() {
				if client.inputResult && message.WriteID != 0 {
					answered = client.queueControl(protocol.WriteAccepted{Type: "write_accepted", WriteID: message.WriteID})
				}
			})
			if err != nil {
				if !client.inputResult || message.WriteID == 0 {
					s.logger.Warn("input rejected for a client without input_result", "err", err)
					return
				}
				if !client.queueControl(protocol.HolderError{
					Type: "holder_error", Kind: inputErrorKind(err), WriteID: message.WriteID, Message: err.Error(),
				}) {
					return
				}
			} else if !answered {
				return
			}
		case "close_stdin":
			if err := s.input.PushClose(); err != nil {
				s.reportHolderError(protocol.HolderError{
					Kind: protocol.ErrorCloseStdinRejected, Message: "close_stdin rejected: " + err.Error(),
				}, client.id)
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
			s.reportHolderError(protocol.HolderError{
				Kind: protocol.ErrorUnsupportedMessage, Message: "unsupported client message: " + message.Type,
			}, client.id)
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
			// The input was accepted already; say so apart from the
			// agent's own stderr.
			s.reportHolderError(protocol.HolderError{
				Kind: protocol.ErrorStdinWriteFailed, WriteID: item.writeID, Message: "agent stdin is closed: " + err.Error(),
			}, item.clientID)
		}
		s.input.Done(item)
	}
}

// reportHolderError tells the attached client about a holder error that
// answers no pending input: as holder_error to a client with input_result,
// as a stderr record to one without (its only way to see it). With none
// attached it waits for the next client with input_result. from is the
// connection the error concerns; its WriteID is kept only for that one.
func (s *server) reportHolderError(e protocol.HolderError, from uint64) {
	e.Type = "holder_error"
	s.logger.Warn("holder error", "kind", e.Kind, "write_id", e.WriteID, "err", e.Message)
	if s.clients.deliverError(e, from) {
		s.writeHolderErrorsToStderr([]protocol.HolderError{e})
	}
}

// writeHolderErrorsToStderr is how a client without input_result sees
// holder errors (protocol.HolderError).
func (s *server) writeHolderErrorsToStderr(errs []protocol.HolderError) {
	for _, e := range errs {
		s.appendErrorFrame("holder: " + e.Message + "\n")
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

func (m *clientManager) candidate(conn net.Conn) *connectedClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	if m.candidates == nil {
		m.candidates = make(map[uint64]net.Conn)
	}
	m.candidates[m.nextID] = conn
	return &connectedClient{id: m.nextID, conn: conn, controlWake: make(chan struct{}, 1)}
}

// promote installs the client only after it completed the hello handshake. A
// socket liveness probe connects and closes before hello, so it cannot evict
// the daemon that is already attached. Older handshakes cannot acknowledge
// output or replace a newer client, even after that client disconnects.
func (m *clientManager) promote(client *connectedClient, ack func() error) (promoted, replacedAttached bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, pending := m.candidates[client.id]; !pending || client.id <= m.promotedID {
		return false, false
	}
	if err := ack(); err != nil {
		return false, false
	}
	delete(m.candidates, client.id)
	if m.current != nil {
		replacedAttached = m.current.attached
		_ = m.current.conn.Close()
	}
	m.promotedID = client.id
	m.current = client
	return true, replacedAttached
}

func (m *clientManager) isCurrent(id uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.current != nil && m.current.id == id
}

// attach marks the current client attached and hands it the holder errors
// kept while none was: queued as holder_error, or returned for stderr
// records when it has no input_result.
func (m *clientManager) attach(id uint64) (bool, []protocol.HolderError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current == nil || m.current.id != id || m.current.attached {
		return false, nil
	}
	m.current.attached = true
	kept := m.undelivered
	m.undelivered = nil
	if !m.current.inputResult {
		return true, kept
	}
	for _, e := range kept {
		if !m.current.queueControl(e) {
			break
		}
	}
	return true, nil
}

// deliverError queues a holder error for the attached client, or keeps it
// for the next one while none is attached. It is true when the attached
// client does not take holder_error and should get a stderr record.
func (m *clientManager) deliverError(e protocol.HolderError, from uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.deliverErrorLocked(e, from)
}

func (m *clientManager) deliverErrorLocked(e protocol.HolderError, from uint64) bool {
	if current := m.current; current != nil && current.attached {
		if !current.inputResult {
			return true
		}
		if current.id != from {
			e.WriteID = 0 // another connection's write ids mean nothing here
		}
		if !current.queueControl(e) {
			_ = current.conn.Close()
		}
		return false
	}
	e.WriteID = 0
	if len(m.undelivered) == maxUndeliveredErrors {
		m.undelivered = append(m.undelivered[:0], m.undelivered[1:]...)
	}
	m.undelivered = append(m.undelivered, e)
	return false
}

// remove forgets a connection that has ended and reports whether it was
// the attached one. The holder errors still queued for it go to the
// attached client or wait for the next, like new ones (deliverError); those
// for an attached client without input_result are returned for stderr.
// Its answers to inputs go with it.
func (m *clientManager) remove(client *connectedClient) (bool, []protocol.HolderError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.candidates, client.id)
	attached := false
	if m.current != nil && m.current.id == client.id {
		attached = m.current.attached
		m.current = nil
	}
	var stderr []protocol.HolderError
	for _, message := range client.takeControl() {
		e, ok := message.(protocol.HolderError)
		if !ok || protocol.AnswersInput(e.Kind) {
			continue
		}
		if m.deliverErrorLocked(e, client.id) {
			stderr = append(stderr, e)
		}
	}
	return attached, stderr
}

func (m *clientManager) closeCurrent() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.current != nil {
		_ = m.current.conn.Close()
		m.current = nil
	}
	for id, conn := range m.candidates {
		_ = conn.Close()
		delete(m.candidates, id)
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
		var same bool
		same, err = s.store.OwnsPath()
		owned = err == nil && same
	}
	if owned {
		if err := s.store.Remove(); err != nil {
			s.logger.Error("remove holder spool", "err", err)
			owned = false
		}
	} else {
		_ = s.store.Close()
	}
	if owned {
		claimedMetadataPath := s.metadataPath + "." + s.config.HolderID + ".done"
		if err := claimMetadata(s.metadataPath, claimedMetadataPath); err != nil {
			s.logger.Warn("claim holder metadata for cleanup", "err", err)
			s.markAcknowledged()
		} else if claimed, err := discovery.Load(claimedMetadataPath); err != nil || claimed.HolderID != s.config.HolderID {
			owned = false
			if _, statErr := os.Stat(s.metadataPath); errors.Is(statErr, os.ErrNotExist) {
				_ = os.Rename(claimedMetadataPath, s.metadataPath)
			}
		} else {
			_ = os.Remove(claimedMetadataPath)
		}
	}
	_ = os.Remove(s.socketPath)
	s.removeLog()
}

// markAcknowledged rewrites holder.json, which could not be removed after
// the spool was, so that it does not stay "running" for a spool that is
// gone. It leaves alone metadata that another holder wrote meanwhile.
func (s *server) markAcknowledged() {
	metadata, err := discovery.Load(s.metadataPath)
	if err != nil || metadata.HolderID != s.config.HolderID {
		return
	}
	metadata.Status = discovery.StatusAcknowledged
	metadata.PID = 0
	metadata.ClearAgent()
	metadata.EndedAt = time.Now().UTC()
	// The same retrying rename as the claim: on Windows a reader holding
	// holder.json open keeps both from replacing it.
	if err := discovery.WriteWith(s.metadataPath, metadata, claimMetadata); err != nil {
		s.logger.Error("holder.json stays running for a removed spool; discovery skips it", "err", err)
	}
}

func (s *server) removeLog() {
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

const inputItemOverhead = 64

type inputItem struct {
	data  []byte
	close bool
	cost  int
	// The connection and write id the input came with, to report a
	// failed write to stdin against (reportHolderError).
	clientID uint64
	writeID  uint64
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

// PushData queues an input. accepted, if not nil, runs once it is queued
// and before the writer can take it, with the queue held.
//
// An input that does not fit is refused as a whole and leaves the queue as
// it was: inputs are whole messages (runtime.Transport.Write), so dropping
// one does not leave part of a message at the agent, and later inputs are
// taken as usual.
func (queue *inputQueue) PushData(data []byte, clientID, writeID uint64, accepted func()) error {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	if queue.stopped || queue.stdinClosing {
		return errInputClosed
	}
	cost := len(data) + inputItemOverhead
	if cost < inputItemOverhead || cost > queue.maxBytes-queue.queuedBytes {
		return errInputQueueFull
	}
	copyData := append([]byte(nil), data...)
	queue.pending = append(queue.pending, inputItem{data: copyData, cost: cost, clientID: clientID, writeID: writeID})
	queue.queuedBytes += cost
	if accepted != nil {
		accepted()
	}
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
	queue.queuedBytes -= item.cost
	if queue.queuedBytes < 0 {
		panic("holder input queue byte count underflow")
	}
}

func inputErrorKind(err error) string {
	if errors.Is(err, errInputQueueFull) {
		return protocol.ErrorInputQueueOverflow
	}
	return protocol.ErrorStdinClosed
}

func (queue *inputQueue) Stop() {
	queue.mu.Lock()
	defer queue.mu.Unlock()
	queue.stopped = true
	queue.notify()
}
