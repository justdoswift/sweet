// Package sweet is gexi's own coding agent. It drives Pi's RPC mode: Pi owns
// the agent loop, tools, models, and sessions; sweet is the front end that
// speaks JSONL to `pi --mode rpc`.
package sweet

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Version is sweet's own version, independent of both Gexi and the Pi it
// runs on. Sweet releases bump this and update themselves from the sweet
// repository's release feed.
const Version = "0.0.84"

// Config describes how to start the Pi process behind a Client.
type Config struct {
	Pi   string   // pi executable; "pi" when empty
	Args []string // extra arguments, such as --continue
	Dir  string   // working directory; the process's when empty
	Env  []string // environment; the process's when nil
	// KeepRawStream keeps the full JSONL line for streaming message_update
	// events. The TUI only needs the event fields; full trace logging needs
	// the original snapshots too.
	KeepRawStream bool
}

// AssistantEvent is one content-block update inside a message_update event.
type AssistantEvent struct {
	Type         string `json:"type"`
	ContentIndex int    `json:"contentIndex,omitempty"`
	Delta        string `json:"delta,omitempty"`
	Content      string `json:"content,omitempty"`
	ToolName     string `json:"toolName,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Attempt      int    `json:"attempt,omitempty"`
	DelayMs      int64  `json:"delayMs,omitempty"`
}

// Usage is the token accounting for one assistant response.
type Usage struct {
	Input       int  `json:"input"`
	Output      int  `json:"output"`
	CacheRead   int  `json:"cacheRead"`
	CacheWrite  int  `json:"cacheWrite"`
	Reasoning   *int `json:"reasoning,omitempty"`
	TotalTokens int  `json:"totalTokens"`
}

// EffectiveParentToolCallID returns the parent call id that owns this tool
// call. Runtimes that emit nested calls from codemode (PiG) encode the parent
// only in the call id as "<parent>/<index>" without a parentToolCallId field;
// falling back to that prefix keeps nested calls from being counted as
// top-level. An explicit parentToolCallId always wins.
func (r Record) EffectiveParentToolCallID() string {
	if r.ParentToolCallID != "" {
		return r.ParentToolCallID
	}
	id := r.ToolCallID
	i := strings.LastIndexByte(id, '/')
	if i <= 0 || i == len(id)-1 {
		return ""
	}
	for _, c := range id[i+1:] {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return id[:i]
}

// Record is one JSONL line from Pi: a command response, a session event, or
// an extension UI request. The protocol's families share a flat object, so
// the fields of all of them live here and only the matching ones are set.
type Record struct {
	Type    string          `json:"type"`
	ID      string          `json:"id,omitempty"`
	Command string          `json:"command,omitempty"`
	Success bool            `json:"success,omitempty"`
	Error   string          `json:"error,omitempty"`
	Data    json.RawMessage `json:"data,omitempty"`

	// message_update
	AssistantMessageEvent *AssistantEvent `json:"assistantMessageEvent,omitempty"`
	Usage                 *Usage          `json:"usage,omitempty"`
	// message_start, message_end, turn_end, agent_end; a string on an
	// extension UI request.
	Message json.RawMessage `json:"message,omitempty"`
	// tool_execution_start, tool_execution_update, tool_execution_end
	ToolCallID       string          `json:"toolCallId,omitempty"`
	ParentToolCallID string          `json:"parentToolCallId,omitempty"`
	ToolName         string          `json:"toolName,omitempty"`
	Args             json.RawMessage `json:"args,omitempty"`
	PartialResult    json.RawMessage `json:"partialResult,omitempty"`
	Result           json.RawMessage `json:"result,omitempty"`
	DurationMs       int64           `json:"durationMs,omitempty"`
	IsError          bool            `json:"isError,omitempty"`
	// Raw is the original JSONL line, kept so trace logs record every field
	// Pi sent rather than only the ones this struct knows about.
	Raw json.RawMessage `json:"-"`
	// agent_settled
	Aborted bool `json:"aborted,omitempty"`
	// auto_retry_start / auto_retry_end
	Attempt      int    `json:"attempt,omitempty"`
	MaxAttempts  int    `json:"maxAttempts,omitempty"`
	DelayMs      int64  `json:"delayMs,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	FinalError   string `json:"finalError,omitempty"`
	// extension_error
	ExtensionPath string `json:"extensionPath,omitempty"`
	Event         string `json:"event,omitempty"`

	// extension_ui_request
	Method     string   `json:"method,omitempty"`
	Title      string   `json:"title,omitempty"`
	Text       string   `json:"text,omitempty"`
	Options    []string `json:"options,omitempty"`
	NotifyType string   `json:"notifyType,omitempty"`
}

// UIText returns the string an extension UI request carries in its message
// field, which shares its name with a transcript message elsewhere.
func (r Record) UIText() string {
	var s string
	if len(r.Message) > 0 && json.Unmarshal(r.Message, &s) == nil {
		return s
	}
	return ""
}

// Client is one Pi RPC process. Commands go out as JSONL on stdin; responses,
// session events, and extension UI requests come back on stdout.
type Client struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	events chan Record
	stderr *limitedBuffer

	writeMu sync.Mutex
	nextID  atomic.Int64

	pendingMu   sync.Mutex
	pending     map[string]chan Record
	pendingLeaf map[string]bool

	done          chan struct{}
	closed        atomic.Bool
	keepRawStream bool
}

// Start launches `pi --mode rpc` and returns a connected client.
func Start(cfg Config) (*Client, error) {
	path := cfg.Pi
	if path == "" {
		path = "pi"
	}
	args := append([]string{"--mode", "rpc"}, cfg.Args...)
	cmd := exec.Command(path, args...)
	cmd.Dir = cfg.Dir
	cmd.Env = cfg.Env
	stderr := &limitedBuffer{}
	cmd.Stderr = stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := newClient(stdin, stdout)
	c.cmd = cmd
	c.stderr = stderr
	c.keepRawStream = cfg.KeepRawStream
	return c, nil
}

// limitedBuffer keeps the tail of a process's stderr for the final error
// message when the runtime exits unexpectedly.
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
	if b.buf.Len() > 4096 {
		s := b.buf.String()
		b.buf.Reset()
		b.buf.WriteString(s[len(s)-2048:])
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// StderrText returns the tail of the runtime's stderr, for exit reporting.
func (c *Client) StderrText() string {
	if c == nil || c.stderr == nil {
		return ""
	}
	return c.stderr.String()
}

// newClient wires a client to an already-open stream. Start uses the pipes
// of a Pi process; tests use in-memory pipes with a fake Pi.
func newClient(in io.WriteCloser, out io.Reader) *Client {
	c := &Client{
		in:          in,
		events:      make(chan Record, 4096),
		pending:     map[string]chan Record{},
		pendingLeaf: map[string]bool{},
		done:        make(chan struct{}),
	}
	go c.readLoop(out)
	return c
}

func (c *Client) readLoop(out io.Reader) {
	defer close(c.done)
	defer c.failPending()
	reader := bufio.NewReaderSize(out, 64*1024)
	for {
		var buf []byte
		var scanner leafIDScanner
		leafOnly := false
		id := ""
		for {
			frag, err := reader.ReadSlice('\n')
			if len(frag) > 0 {
				if leafOnly {
					scanner.feed(frag)
				} else {
					buf = append(buf, frag...)
					if err == bufio.ErrBufferFull && len(buf) == len(frag) {
						if rid := responseIDFromPrefix(buf); rid != "" && c.isLeafOnly(rid) {
							leafOnly = true
							id = rid
							scanner.feed(buf)
							buf = nil
						}
					}
				}
			}
			if err == bufio.ErrBufferFull {
				continue
			}
			if leafOnly {
				if line := leafOnlyResponseLine(id, scanner.value(), scanner.hasLeafID()); len(line) > 0 {
					c.handle(line)
				}
			} else {
				line := bytes.TrimRight(buf, "\r\n")
				if len(line) > 0 {
					c.handle(line)
				}
			}
			if err != nil {
				return
			}
			break
		}
	}
}

func (c *Client) isLeafOnly(id string) bool {
	c.pendingMu.Lock()
	defer c.pendingMu.Unlock()
	return c.pendingLeaf[id]
}

func responseIDFromPrefix(prefix []byte) string {
	key := []byte("\"id\":")
	i := bytes.Index(prefix, key)
	if i < 0 {
		return ""
	}
	i += len(key)
	for i < len(prefix) && (prefix[i] == ' ' || prefix[i] == '\t') {
		i++
	}
	if i >= len(prefix) || prefix[i] != '"' {
		return ""
	}
	i++
	start := i
	for i < len(prefix) && prefix[i] != '"' {
		i++
	}
	if i >= len(prefix) {
		return ""
	}
	return string(prefix[start:i])
}

type leafIDScanner struct {
	tail  []byte
	id    string
	found bool
}

func (s *leafIDScanner) feed(chunk []byte) {
	data := chunk
	if len(s.tail) > 0 {
		joined := make([]byte, 0, len(s.tail)+len(chunk))
		joined = append(joined, s.tail...)
		joined = append(joined, chunk...)
		data = joined
	}
	key := []byte("\"leafId\"")
	off := 0
	for {
		i := bytes.Index(data[off:], key)
		if i < 0 {
			break
		}
		i += off
		j := i + len(key)
		for j < len(data) && (data[j] == ' ' || data[j] == '\t' || data[j] == '\n' || data[j] == '\r') {
			j++
		}
		if j < len(data) && data[j] == ':' {
			j++
			for j < len(data) && (data[j] == ' ' || data[j] == '\t' || data[j] == '\n' || data[j] == '\r') {
				j++
			}
			if j < len(data) {
				if data[j] == '"' {
					k := j + 1
					for k < len(data) {
						if data[k] == '\\' {
							k += 2
							continue
						}
						if data[k] == '"' {
							s.id = string(data[j+1 : k])
							s.found = true
							break
						}
						k++
					}
				} else if bytes.HasPrefix(data[j:], []byte("null")) {
					s.id = ""
					s.found = true
				}
			}
		}
		off = i + len(key)
		if off >= len(data) {
			break
		}
	}
	if len(data) > 128 {
		s.tail = append(s.tail[:0], data[len(data)-128:]...)
	} else {
		s.tail = append(s.tail[:0], data...)
	}
}

func (s *leafIDScanner) value() string   { return s.id }
func (s *leafIDScanner) hasLeafID() bool { return s.found }

func leafOnlyResponseLine(id, leafID string, found bool) []byte {
	var leaf any
	if found && leafID != "" {
		leaf = leafID
	}
	line, _ := json.Marshal(map[string]any{
		"id": id, "type": "response", "command": "get_tree", "success": true,
		"data": map[string]any{"leafId": leaf},
	})
	return line
}

func (c *Client) handle(line []byte) {
	rec, ok := decodeClientRecord(line, c.keepRawStream)
	if !ok {
		select {
		case c.events <- Record{Type: "parse_error"}:
		case <-c.done:
		}
		return
	}
	if rec.Type == "response" {
		c.pendingMu.Lock()
		ch, ok := c.pending[rec.ID]
		if ok {
			delete(c.pending, rec.ID)
			delete(c.pendingLeaf, rec.ID)
		}
		c.pendingMu.Unlock()
		if ok {
			ch <- rec
			close(ch)
		}
		return
	}
	select {
	case c.events <- rec:
	case <-c.done:
	}
}

func (c *Client) failPending() {
	c.pendingMu.Lock()
	pending := c.pending
	c.pending = map[string]chan Record{}
	c.pendingLeaf = map[string]bool{}
	c.pendingMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

// Call sends one command and waits for the response carrying its id. Other
// commands may be in flight: responses are matched by id, not by order.
func (c *Client) Call(ctx context.Context, command map[string]any) (Record, error) {
	return c.call(ctx, command, false)
}

// CallLeafID asks Pi for the session tree but keeps only its leafId. The tree
// can be tens of megabytes on a long session, so the response is scanned as
// it streams instead of being decoded into a Record.
func (c *Client) CallLeafID(ctx context.Context) (Record, error) {
	return c.call(ctx, map[string]any{"type": "get_tree"}, true)
}

func (c *Client) call(ctx context.Context, command map[string]any, leafOnly bool) (Record, error) {
	id := "sweet-" + strconv.FormatInt(c.nextID.Add(1), 10)
	payload := make(map[string]any, len(command)+1)
	for k, v := range command {
		payload[k] = v
	}
	payload["id"] = id
	line, err := json.Marshal(payload)
	if err != nil {
		return Record{}, err
	}
	ch := make(chan Record, 1)
	c.pendingMu.Lock()
	c.pending[id] = ch
	if leafOnly {
		c.pendingLeaf[id] = true
	}
	c.pendingMu.Unlock()

	c.writeMu.Lock()
	_, err = c.in.Write(append(line, '\n'))
	c.writeMu.Unlock()
	if err != nil {
		c.pendingMu.Lock()
		delete(c.pending, id)
		delete(c.pendingLeaf, id)
		c.pendingMu.Unlock()
		return Record{}, err
	}

	select {
	case rec, ok := <-ch:
		if !ok {
			return Record{}, errors.New("pi exited")
		}
		return rec, nil
	case <-ctx.Done():
		c.pendingMu.Lock()
		delete(c.pending, id)
		delete(c.pendingLeaf, id)
		c.pendingMu.Unlock()
		return Record{}, ctx.Err()
	case <-c.done:
		return Record{}, errors.New("pi exited")
	}
}

// send writes one record without waiting for a response, for the extension
// UI sub-protocol whose answers are not commands.
func (c *Client) send(payload map[string]any) error {
	line, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.in.Write(append(line, '\n'))
	return err
}

// Image is one image attached to a prompt, in Pi's ImageContent shape.
type Image struct {
	Type     string `json:"type"`
	Data     string `json:"data"`
	MimeType string `json:"mimeType"`
}

// Prompt starts a run on a new user message, with optional image attachments.
func (c *Client) Prompt(ctx context.Context, text string, images ...Image) (Record, error) {
	return c.PromptWithBehavior(ctx, text, "", images...)
}

// PromptWithBehavior starts a run when Pi is idle and queues the message with
// streamingBehavior ("steer" or "followUp") when Pi is already running. Pi's
// separate steer command only enqueues and does not start an idle run, so
// using prompt avoids leaving a message stranded after a turn settles.
func (c *Client) PromptWithBehavior(ctx context.Context, text, streamingBehavior string, images ...Image) (Record, error) {
	cmd := map[string]any{"type": "prompt", "message": text}
	if streamingBehavior != "" {
		cmd["streamingBehavior"] = streamingBehavior
	}
	if len(images) > 0 {
		cmd["images"] = images
	}
	return c.Call(ctx, cmd)
}

// Steer queues a message for the running agent, delivered after the current
// assistant turn and its tool calls. It uses prompt with streamingBehavior so
// an idle Pi still starts a run instead of leaving the message stranded.
func (c *Client) Steer(ctx context.Context, text string, images ...Image) (Record, error) {
	return c.PromptWithBehavior(ctx, text, "steer", images...)
}

// Abort stops the current run and waits for Pi to become idle.
func (c *Client) Abort(ctx context.Context) (Record, error) {
	return c.Call(ctx, map[string]any{"type": "abort"})
}

// AnswerExtension replies to an extension UI dialog request.
func (c *Client) AnswerExtension(id string, response map[string]any) error {
	payload := make(map[string]any, len(response)+2)
	for k, v := range response {
		payload[k] = v
	}
	payload["type"] = "extension_ui_response"
	payload["id"] = id
	return c.send(payload)
}

// Events is the stream of session events and extension UI requests.
func (c *Client) Events() <-chan Record { return c.events }

// Done closes when Pi's stdout ends and the process is gone.
func (c *Client) Done() <-chan struct{} { return c.done }

// Close ends Pi's stdin, which makes RPC mode exit, and waits for it. A Pi
// that does not exit within two seconds is killed.
func (c *Client) Close() error {
	if c.closed.Swap(true) {
		return nil
	}
	_ = c.in.Close()
	if c.cmd == nil {
		<-c.done
		return nil
	}
	waited := make(chan error, 1)
	go func() { waited <- c.cmd.Wait() }()
	select {
	case err := <-waited:
		return err
	case <-time.After(2 * time.Second):
		_ = c.cmd.Process.Kill()
		return <-waited
	}
}
