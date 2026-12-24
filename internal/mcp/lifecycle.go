package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/XiaoBinGan/golang-anything/internal/process"
)

// cancelledGrace is how long shutdown waits for cancelled tool calls after their process
// groups have been killed. A cancelled call still gets no response and no final progress.
const cancelledGrace = 2 * time.Second

// replyGrace lets a quick call finish before a later protocol request overtakes it. A long
// call still yields to ping and other control requests within this small window.
const replyGrace = 25 * time.Millisecond

// replySlot is one request's position in the response stream. Tool calls and control
// requests are resolved concurrently, but replies stay ordered unless a control request has
// waited past replyGrace behind a slow tool call.
type replySlot struct {
	ready   bool
	written bool
	reply   *response
	eager   bool
}

// activeCall is one in-flight tools/call. The flag is atomic because the notification
// handler cancels it while its worker may be blocked in a tool.
type activeCall struct {
	key       string
	name      string
	slot      *replySlot
	token     any
	hasToken  bool
	cancelled atomic.Bool
	// gateAcquired is protected by mcpServer.mu. Cancelling an active call releases the
	// tool gate so a queued live call can run while the cancelled worker winds down.
	gateAcquired bool
}

type callWorker struct {
	call *activeCall
	done chan struct{}
}

// mcpServer owns the ordered response stream, the in-flight calls and the single tool gate.
// The gate serializes tool execution because the delegated CLI path redirects os.Stdout.
type mcpServer struct {
	enc *json.Encoder
	log io.Writer

	mu       sync.Mutex
	gateCond *sync.Cond
	order    []*replySlot
	workers  []*callWorker
	running  map[string]*activeCall
	gateBusy bool
	closed   bool
}

func newMCPServer(out io.Writer, log io.Writer) *mcpServer {
	s := &mcpServer{
		enc:     json.NewEncoder(out),
		log:     log,
		running: map[string]*activeCall{},
	}
	s.gateCond = sync.NewCond(&s.mu)
	return s
}

// serve is the concurrent JSON-RPC loop. tools/call runs on a worker so ping and
// notifications/cancelled are read while a tool is still running.
func serve(in io.Reader, out io.Writer, log io.Writer) error {
	s := newMCPServer(out, log)
	reader := bufio.NewReaderSize(in, 1<<20)
	const maxLine = 64 << 20
	for {
		line, err := readLine(reader, maxLine)
		if len(line) > 0 {
			if stop := s.answer(line); stop != nil {
				err = stop
				break
			}
		}
		if err != nil {
			if err == errTooLong {
				slot := s.addSlot(true)
				s.resolveGrace(slot, &response{JSONRPC: "2.0", Error: &rpcError{Code: -32600, Message: "request line longer than 64 MB"}}, replyGrace)
				continue
			}
			if err != io.EOF {
				s.finishWorkers()
				return err
			}
			break
		}
	}
	s.finishWorkers()
	return nil
}

func (s *mcpServer) addSlot(eager bool) *replySlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := &replySlot{eager: eager}
	s.order = append(s.order, slot)
	return slot
}

// writeLocked writes one protocol message. The caller holds s.mu, which also keeps stdout
// writes whole and ordered.
func (s *mcpServer) writeLocked(message any) error {
	if s.closed {
		return nil
	}
	return s.enc.Encode(message)
}

// notify writes a notification immediately: notifications do not belong to the response
// ordering slots.
func (s *mcpServer) notify(message any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.writeLocked(message)
}

// flushLocked writes ready replies from the head of the request order. Eager replies that
// already overtook a slow call are marked written and skipped here.
func (s *mcpServer) flushLocked() {
	for len(s.order) > 0 {
		slot := s.order[0]
		if !slot.written && !slot.ready {
			return
		}
		if !slot.written {
			if slot.reply != nil {
				_ = s.writeLocked(*slot.reply)
			}
			slot.written = true
		}
		s.order = s.order[1:]
	}
}

// pendingBeforeLocked reports whether any earlier response has not yet been written.
func (s *mcpServer) pendingBeforeLocked(slot *replySlot) bool {
	for _, earlier := range s.order {
		if earlier == slot {
			return false
		}
		if !earlier.written {
			return true
		}
	}
	return false
}

// resolve stores a reply in its slot. An eager reply waits up to grace for earlier replies,
// then overtakes a slow call; ordinary tool replies always keep request order.
func (s *mcpServer) resolveGrace(slot *replySlot, reply *response, grace time.Duration) {
	deadline := time.Now().Add(grace)
	for {
		s.mu.Lock()
		if s.closed || slot.written {
			s.mu.Unlock()
			return
		}
		if !slot.eager || !s.pendingBeforeLocked(slot) || !time.Now().Before(deadline) {
			if !slot.ready {
				slot.ready = true
				slot.reply = reply
			}
			if slot.eager && !slot.written {
				if slot.reply != nil {
					_ = s.writeLocked(*slot.reply)
				}
				slot.written = true
			}
			s.flushLocked()
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		time.Sleep(time.Millisecond)
	}
}

// answer handles one input line. A non-nil return stops the server.
func (s *mcpServer) answer(line []byte) error {
	if len(bytes.TrimSpace(line)) == 0 {
		return nil
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		slot := s.addSlot(true)
		s.resolveGrace(slot, &response{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error"}}, replyGrace)
		return nil
	}
	if req.Method == "notifications/cancelled" {
		s.cancelRequest(cancelRequestKey(req.Params))
		return nil
	}
	// JSON-RPC notifications never run tools and never receive a response.
	if len(req.ID) == 0 {
		_, _ = handle(req, s.log)
		return nil
	}
	if req.Method == "tools/call" {
		s.startToolCall(req)
		return nil
	}
	reply, _ := handle(req, s.log)
	slot := s.addSlot(true)
	s.resolveGrace(slot, &reply, replyGrace)
	return nil
}

// startToolCall registers an in-flight call, emits its running progress and queues its
// worker. Cancellation before the worker reaches the tool gate is observed there.
func (s *mcpServer) startToolCall(req request) {
	params := paramsObject(req.Params)
	name, _ := params["name"].(string)
	token, hasToken := progressTokenOf(req)
	call := &activeCall{
		key:      canonicalID(req.ID),
		name:     name,
		slot:     s.addSlot(false),
		token:    token,
		hasToken: hasToken,
	}
	s.mu.Lock()
	s.running[call.key] = call
	worker := &callWorker{call: call, done: make(chan struct{})}
	s.workers = append(s.workers, worker)
	s.mu.Unlock()
	if call.hasToken {
		s.notify(progressMessage(call.token, 0, fmt.Sprintf("running %s", name)))
	}
	go s.runToolCall(req, worker)
}

func (s *mcpServer) acquireGate(call *activeCall) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.gateBusy && !call.cancelled.Load() {
		s.gateCond.Wait()
	}
	if call.cancelled.Load() || s.closed {
		return false
	}
	s.gateBusy = true
	call.gateAcquired = true
	return true
}

func (s *mcpServer) releaseGateLocked(call *activeCall) {
	if !call.gateAcquired {
		return
	}
	call.gateAcquired = false
	s.gateBusy = false
	s.gateCond.Broadcast()
}

// runToolCall executes one call behind the tool gate. A panic becomes the same -32603
// error a client would see for a failed tool, not a server crash.
func (s *mcpServer) runToolCall(req request, worker *callWorker) {
	defer close(worker.done)
	call := worker.call
	if !s.acquireGate(call) {
		s.completeCall(call, nil)
		return
	}
	if call.cancelled.Load() {
		s.releaseCall(call)
		return
	}
	reply, ok := safeHandle(req, s.log)
	if !ok {
		return
	}
	if call.cancelled.Load() {
		s.releaseCall(call)
		return
	}
	s.completeCall(call, &reply)
}

func safeHandle(req request, log io.Writer) (reply response, ok bool) {
	ok = true
	defer func() {
		if recovered := recover(); recovered != nil {
			name, _ := paramsObject(req.Params)["name"].(string)
			reply = response{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &rpcError{Code: -32603, Message: fmt.Sprintf("tool `%s` panicked", name)},
			}
		}
	}()
	reply, _ = handle(req, log)
	return reply, true
}

// completeCall publishes the final progress and reply unless cancellation already resolved
// the slot. It always releases the gate and forgets the running id.
func (s *mcpServer) completeCall(call *activeCall, reply *response) {
	s.mu.Lock()
	s.releaseGateLocked(call)
	defer s.mu.Unlock()
	if s.running[call.key] == call {
		delete(s.running, call.key)
	}
	if call.cancelled.Load() || call.slot.ready || s.closed {
		return
	}
	if call.hasToken {
		failed := reply == nil || reply.Error != nil
		if reply != nil {
			if result, ok := reply.Result.(map[string]any); ok && result["isError"] == true {
				failed = true
			}
		}
		outcome := "finished"
		if failed {
			outcome = "failed"
		}
		_ = s.writeLocked(progressMessage(call.token, 1, fmt.Sprintf("%s %s", call.name, outcome)))
	}
	call.slot.ready = true
	call.slot.reply = reply
	s.flushLocked()
}

// releaseCall releases a cancelled call's gate without writing a response.
func (s *mcpServer) releaseCall(call *activeCall) {
	s.mu.Lock()
	s.releaseGateLocked(call)
	if s.running[call.key] == call {
		delete(s.running, call.key)
	}
	s.mu.Unlock()
}

// cancelCall marks a call cancelled, resolves its slot silently, wakes queued workers and
// kills child process groups started by the active tool. The active worker may still be
// unwinding pure Go work; it will publish nothing once it returns.
func (s *mcpServer) cancelCall(call *activeCall) {
	if !call.cancelled.CompareAndSwap(false, true) {
		return
	}
	s.mu.Lock()
	if s.running[call.key] == call {
		delete(s.running, call.key)
	}
	if call.gateAcquired {
		// Kill while the gate is still held, so a queued call cannot start and have its
		// process group mistaken for the cancelled call's children.
		process.KillRunningProcessGroups()
		s.releaseGateLocked(call)
	}
	if !call.slot.ready {
		call.slot.ready = true
		call.slot.reply = nil
		s.flushLocked()
	}
	s.gateCond.Broadcast()
	s.mu.Unlock()
}

func (s *mcpServer) cancelRequest(key string) {
	if key == "" {
		return
	}
	s.mu.Lock()
	call := s.running[key]
	s.mu.Unlock()
	if call != nil {
		s.cancelCall(call)
	}
}

// finishWorkers waits for live calls and gives cancelled calls a bounded grace after their
// processes were killed. Response slots left behind are resolved without output.
func (s *mcpServer) finishWorkers() {
	deadline := time.Now().Add(cancelledGrace)
	for {
		s.mu.Lock()
		var pending []*callWorker
		for _, worker := range s.workers {
			select {
			case <-worker.done:
			default:
				pending = append(pending, worker)
			}
		}
		if len(pending) == 0 {
			s.closed = true
			for _, slot := range s.order {
				if !slot.ready {
					slot.ready = true
					slot.reply = nil
				}
			}
			s.flushLocked()
			s.mu.Unlock()
			return
		}
		var live *callWorker
		for _, worker := range pending {
			if !worker.call.cancelled.Load() {
				live = worker
				break
			}
		}
		s.mu.Unlock()
		if live != nil {
			<-live.done
			continue
		}
		if time.Now().After(deadline) {
			s.mu.Lock()
			s.closed = true
			s.mu.Unlock()
			return
		}
		select {
		case <-pending[0].done:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// progressTokenOf reads params._meta.progressToken. Only strings and JSON integers count.
func progressTokenOf(req request) (any, bool) {
	var params struct {
		Meta map[string]json.RawMessage `json:"_meta"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return nil, false
	}
	raw, ok := params.Meta["progressToken"]
	if !ok {
		return nil, false
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return nil, false
	}
	switch token := value.(type) {
	case string:
		return token, true
	case json.Number:
		text := token.String()
		if _, err := strconv.ParseInt(text, 10, 64); err == nil {
			return token, true
		}
		if _, err := strconv.ParseUint(text, 10, 64); err == nil {
			return token, true
		}
	}
	return nil, false
}

func progressMessage(token any, done int, message string) map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/progress",
		"params": map[string]any{
			"progressToken": token,
			"progress":      done,
			"total":         1,
			"message":       message,
		},
	}
}

// canonicalID matches request ids the way the upstream server keys its running map: the JSON
// encoding of the id, so 1 and "1" are different calls.
func canonicalID(raw json.RawMessage) string {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return string(bytes.TrimSpace(raw))
	}
	out, err := json.Marshal(value)
	if err != nil {
		return string(bytes.TrimSpace(raw))
	}
	return string(out)
}

func cancelRequestKey(raw json.RawMessage) string {
	var params struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if err := json.Unmarshal(raw, &params); err != nil || len(params.RequestID) == 0 {
		return ""
	}
	return canonicalID(params.RequestID)
}
