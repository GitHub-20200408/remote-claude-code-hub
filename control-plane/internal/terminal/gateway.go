package terminal

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	transport "github.com/remote-claude-code-hub/control-plane/internal/websocket"
)

const maxPendingBytes = 2 * 1024 * 1024

type AgentGateway interface {
	SendCommand(ctx context.Context, requestID, agentID, messageType, responseType string, payload any) (json.RawMessage, error)
	SendEvent(agentID, messageType string, payload any) error
	SendBinary(agentID string, data []byte) error
}

type Gateway struct {
	sessions *session.Manager
	agents   AgentGateway
	token    string

	mu          sync.Mutex
	attachments map[string]*browserPeer
}

type browserPeer struct {
	sessionID string
	agentID   string
	conn      *transport.Connection

	mu           sync.Mutex
	ready        bool
	closed       bool
	lastSequence uint64
	pending      []pendingFrame
	pendingBytes int
}

type pendingFrame struct {
	sequence uint64
	data     []byte
}

func NewGateway(sessions *session.Manager, agents AgentGateway, token string) *Gateway {
	return &Gateway{sessions: sessions, agents: agents, token: token, attachments: make(map[string]*browserPeer)}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.token == "" {
		http.Error(w, "browser terminal authentication is not configured", http.StatusServiceUnavailable)
		return
	}
	conn, err := transport.UpgradeBrowser(w, r)
	if err != nil {
		return
	}
	peer, message, err := g.attach(r, conn)
	if err != nil {
		g.writeError(conn, message.RequestID, errorCode(err), err.Error(), false)
		_ = conn.Close()
		return
	}
	defer g.disconnect(peer)
	g.readBrowser(peer)
}

func (g *Gateway) attach(r *http.Request, conn *transport.Connection) (*browserPeer, envelope, error) {
	messageType, data, err := conn.ReadMessage(time.Now().Add(10 * time.Second))
	var message envelope
	if err != nil || messageType != gorilla.TextMessage || json.Unmarshal(data, &message) != nil || !validEnvelope(message) || message.Type != "terminal.attach" {
		return nil, message, errors.New("first message must be terminal.attach")
	}
	var payload attachPayload
	if err := json.Unmarshal(message.Payload, &payload); err != nil || payload.SessionID == "" || !validTerminalSize(payload.Cols, payload.Rows) {
		return nil, message, errors.New("invalid terminal.attach payload")
	}
	if !g.authenticated(payload.Token) {
		return nil, message, fmt.Errorf("unauthorized")
	}
	current, err := g.sessions.Get(payload.SessionID)
	if err != nil {
		return nil, message, fmt.Errorf("session not found")
	}
	if current.Mode != session.ModeTerminal {
		return nil, message, fmt.Errorf("session mode mismatch")
	}
	peer := &browserPeer{sessionID: payload.SessionID, agentID: current.HostID, conn: conn}
	g.mu.Lock()
	previous := g.attachments[payload.SessionID]
	g.attachments[payload.SessionID] = peer
	g.mu.Unlock()
	if previous != nil {
		previous.close()
	}

	payload.Token = ""
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	response, err := g.agents.SendCommand(ctx, message.RequestID, current.HostID, "terminal.attach", "terminal.attached", payload)
	if err != nil {
		g.remove(peer)
		return nil, message, err
	}
	var attached attachedPayload
	if err := json.Unmarshal(response, &attached); err != nil || attached.SessionID != payload.SessionID {
		g.remove(peer)
		return nil, message, errors.New("invalid terminal.attached response")
	}
	attachedMessage, _ := newEnvelope("terminal.attached", message.RequestID, attached)
	if err := conn.WriteJSON(time.Now().Add(5*time.Second), attachedMessage); err != nil {
		g.remove(peer)
		return nil, message, err
	}
	if err := peer.activate(payload.AfterSequence, attached.Reset); err != nil {
		g.remove(peer)
		return nil, message, err
	}
	return peer, message, nil
}

func (g *Gateway) readBrowser(peer *browserPeer) {
	for {
		messageType, data, err := peer.conn.ReadMessage(time.Time{})
		if err != nil {
			return
		}
		switch messageType {
		case gorilla.TextMessage:
			var message envelope
			if json.Unmarshal(data, &message) != nil || !validEnvelope(message) {
				g.writeError(peer.conn, "", "INVALID_MESSAGE", "invalid terminal control message", false)
				continue
			}
			switch message.Type {
			case "terminal.resize":
				var payload resizePayload
				if json.Unmarshal(message.Payload, &payload) != nil || payload.SessionID != peer.sessionID || !validTerminalSize(payload.Cols, payload.Rows) {
					g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "invalid terminal resize", false)
					continue
				}
				if err := g.agents.SendEvent(peer.agentID, "terminal.resize", payload); err != nil {
					g.writeError(peer.conn, message.RequestID, "AGENT_UNAVAILABLE", err.Error(), true)
					return
				}
			case "terminal.detach":
				_ = g.agents.SendEvent(peer.agentID, "terminal.detach", detachPayload{SessionID: peer.sessionID})
				return
			default:
				g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "unsupported terminal control message", false)
			}
		case gorilla.BinaryMessage:
			frame, err := DecodeFrame(data)
			if err != nil || frame.Type != FrameInput || frame.SessionID != peer.sessionID {
				g.writeError(peer.conn, "", "INVALID_MESSAGE", "invalid terminal input frame", false)
				continue
			}
			if err := g.agents.SendBinary(peer.agentID, data); err != nil {
				g.writeError(peer.conn, "", "AGENT_UNAVAILABLE", err.Error(), true)
				return
			}
		}
	}
}

func (g *Gateway) HandleAgentTerminal(agentID string, data []byte) error {
	frame, err := DecodeFrame(data)
	if err != nil || frame.Type != FrameOutput {
		return errors.New("invalid agent terminal output frame")
	}
	current, err := g.sessions.Get(frame.SessionID)
	if err != nil || current.HostID != agentID {
		return errors.New("terminal session host ownership mismatch")
	}
	g.mu.Lock()
	peer := g.attachments[frame.SessionID]
	g.mu.Unlock()
	if peer == nil || peer.agentID != agentID {
		return nil
	}
	return peer.write(frame.Sequence, data)
}

func (g *Gateway) CloseSession(sessionID, code, message string) {
	g.mu.Lock()
	peer := g.attachments[sessionID]
	delete(g.attachments, sessionID)
	g.mu.Unlock()
	if peer == nil {
		return
	}
	g.writeError(peer.conn, "", code, message, false)
	peer.close()
	_ = g.agents.SendEvent(peer.agentID, "terminal.detach", detachPayload{SessionID: sessionID})
}

func (g *Gateway) AgentDisconnected(agentID string) {
	g.mu.Lock()
	peers := make([]*browserPeer, 0)
	for _, peer := range g.attachments {
		if peer.agentID == agentID {
			peers = append(peers, peer)
		}
	}
	g.mu.Unlock()
	for _, peer := range peers {
		peer.close()
	}
}

func (g *Gateway) disconnect(peer *browserPeer) {
	g.remove(peer)
	_ = g.agents.SendEvent(peer.agentID, "terminal.detach", detachPayload{SessionID: peer.sessionID})
	peer.close()
}

func (g *Gateway) remove(peer *browserPeer) {
	g.mu.Lock()
	if g.attachments[peer.sessionID] == peer {
		delete(g.attachments, peer.sessionID)
	}
	g.mu.Unlock()
}

func (g *Gateway) authenticated(token string) bool {
	if token == "" {
		return false
	}
	expected := sha256.Sum256([]byte(g.token))
	provided := sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(expected[:], provided[:]) == 1
}

func (g *Gateway) writeError(conn *transport.Connection, requestID, code, message string, retryable bool) {
	response, _ := newEnvelope("error", requestID, errorPayload{Code: code, Message: message, Retryable: retryable})
	_ = conn.WriteJSON(time.Now().Add(5*time.Second), response)
}

func (p *browserPeer) activate(after uint64, reset bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("browser terminal connection is closed")
	}
	p.ready = true
	if reset {
		p.lastSequence = 0
	} else {
		p.lastSequence = after
	}
	sort.Slice(p.pending, func(i, j int) bool { return p.pending[i].sequence < p.pending[j].sequence })
	pending := p.pending
	p.pending = nil
	p.pendingBytes = 0
	for _, frame := range pending {
		if frame.sequence <= p.lastSequence {
			continue
		}
		if err := p.conn.WriteBinary(time.Now().Add(5*time.Second), frame.data); err != nil {
			return err
		}
		p.lastSequence = frame.sequence
	}
	return nil
}

func (p *browserPeer) write(sequence uint64, data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("browser terminal connection is closed")
	}
	if !p.ready {
		if p.pendingBytes+len(data) > maxPendingBytes {
			return errors.New("browser terminal pending output limit exceeded")
		}
		p.pending = append(p.pending, pendingFrame{sequence: sequence, data: append([]byte(nil), data...)})
		p.pendingBytes += len(data)
		return nil
	}
	if sequence <= p.lastSequence {
		return nil
	}
	if err := p.conn.WriteBinary(time.Now().Add(5*time.Second), data); err != nil {
		return err
	}
	p.lastSequence = sequence
	return nil
}

func (p *browserPeer) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.mu.Unlock()
	_ = p.conn.Close()
}

func errorCode(err error) string {
	if err.Error() == "unauthorized" {
		return "UNAUTHORIZED"
	}
	if err.Error() == "session not found" {
		return "SESSION_NOT_FOUND"
	}
	if err.Error() == "session mode mismatch" {
		return "SESSION_MODE_MISMATCH"
	}
	return "TERMINAL_ATTACH_FAILED"
}
