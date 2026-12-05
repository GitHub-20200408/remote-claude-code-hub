package terminal

import (
	"bytes"
	"io"
	"sync"
	"testing"
	"time"
)

type fakeConnector struct {
	session *fakeSession
}

type fakeSession struct {
	reads  chan []byte
	mu     sync.Mutex
	writes bytes.Buffer
	size   Size
	closed bool
}

func (f *fakeConnector) attach(string, Size) (terminalSession, error) {
	return f.session, nil
}

func (f *fakeSession) Read(buffer []byte) (int, error) {
	data, ok := <-f.reads
	if !ok {
		return 0, io.EOF
	}
	return copy(buffer, data), nil
}

func (f *fakeSession) Write(data []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes.Write(data)
}

func (f *fakeSession) Resize(size Size) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.size = size
	return nil
}

func (f *fakeSession) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func TestManagerStreamsReplaysAndDetachesWithoutClosing(t *testing.T) {
	session := &fakeSession{reads: make(chan []byte)}
	manager := newManager(&fakeConnector{session: session})
	result, err := manager.Attach(AttachPayload{SessionID: "session-1", Cols: 80, Rows: 24})
	if err != nil || !result.Response.Reset {
		t.Fatalf("first attach = %+v, %v", result, err)
	}
	session.reads <- []byte("hello")
	waitForSequence(t, manager, "session-1", 1)

	replay, err := manager.Attach(AttachPayload{SessionID: "session-1", AfterSequence: 0, Cols: 80, Rows: 24})
	if err != nil || !replay.Response.Reset || len(replay.Replay) != 1 || string(replay.Replay[0].Payload) != "hello" {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	current, err := manager.Attach(AttachPayload{SessionID: "session-1", AfterSequence: 1, Cols: 80, Rows: 24})
	if err != nil || current.Response.Reset || len(current.Replay) != 0 {
		t.Fatalf("current attach = %+v, %v", current, err)
	}
	if err := manager.Write("session-1", []byte("input")); err != nil {
		t.Fatal(err)
	}
	if err := manager.Resize(ResizePayload{SessionID: "session-1", Cols: 100, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Detach("session-1"); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	closed, size, written := session.closed, session.size, session.writes.String()
	session.mu.Unlock()
	if closed || size.Cols != 100 || size.Rows != 40 || written != "input" {
		t.Fatalf("session state: closed=%v size=%+v input=%q", closed, size, written)
	}
	if err := manager.Close("session-1"); err != nil {
		t.Fatal(err)
	}
}

func TestManagerBoundsOutputCache(t *testing.T) {
	session := &fakeSession{reads: make(chan []byte, 130)}
	manager := newManager(&fakeConnector{session: session})
	if _, err := manager.Attach(AttachPayload{SessionID: "session-1", Cols: 80, Rows: 24}); err != nil {
		t.Fatal(err)
	}
	payload := bytes.Repeat([]byte{'x'}, 16*1024)
	for range 130 {
		session.reads <- payload
	}
	waitForSequence(t, manager, "session-1", 130)
	current, _ := manager.get("session-1")
	current.mu.Lock()
	defer current.mu.Unlock()
	if current.bytes > maxCachedBytes || len(current.cache) >= 130 || current.cache[0].Sequence <= 1 {
		t.Fatalf("cache was not bounded: bytes=%d frames=%d first=%d", current.bytes, len(current.cache), current.cache[0].Sequence)
	}
}

func TestManagerValidatesSize(t *testing.T) {
	manager := newManager(&fakeConnector{session: &fakeSession{reads: make(chan []byte)}})
	if _, err := manager.Attach(AttachPayload{SessionID: "session-1", Cols: 0, Rows: 24}); err == nil {
		t.Fatal("zero columns were accepted")
	}
}

func waitForSequence(t *testing.T, manager *Manager, sessionID string, sequence uint64) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		current, err := manager.get(sessionID)
		if err == nil {
			current.mu.Lock()
			latest := current.latest
			current.mu.Unlock()
			if latest == sequence {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("session %s did not reach sequence %d", sessionID, sequence)
}
