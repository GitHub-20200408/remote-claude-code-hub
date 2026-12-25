package chat

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	gorilla "github.com/gorilla/websocket"
	"github.com/remote-claude-code-hub/control-plane/internal/session"
	transport "github.com/remote-claude-code-hub/control-plane/internal/websocket"
)

const maxPendingBytes = 2 * 1024 * 1024

type AgentGateway interface {
	SendCommand(ctx context.Context, requestID, agentID, messageType, responseType string, payload any) (json.RawMessage, error)
}

type gatewayError struct {
	code    string
	message string
}

func (e *gatewayError) Error() string { return e.message }

type Gateway struct {
	store    *Store
	sessions *session.Manager
	agents   AgentGateway
	token    string

	eventMu     sync.Mutex
	mu          sync.Mutex
	attachments map[string]map[*browserPeer]struct{}
}

type browserPeer struct {
	sessionID string
	agentID   string
	conn      *transport.Connection

	mu           sync.Mutex
	ready        bool
	closed       bool
	lastSequence uint64
	pending      []pendingEvent
	pendingBytes int
}

type pendingEvent struct {
	sequence uint64
	message  envelope
}

func NewGateway(store *Store, sessions *session.Manager, agents AgentGateway, token string) *Gateway {
	return &Gateway{store: store, sessions: sessions, agents: agents, token: token, attachments: make(map[string]map[*browserPeer]struct{})}
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.token == "" {
		http.Error(w, "browser chat authentication is not configured", http.StatusServiceUnavailable)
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
	g.readBrowser(r.Context(), peer)
}

func (g *Gateway) attach(r *http.Request, conn *transport.Connection) (*browserPeer, envelope, error) {
	messageType, data, err := conn.ReadMessage(time.Now().Add(10 * time.Second))
	var message envelope
	if err != nil || messageType != gorilla.TextMessage || json.Unmarshal(data, &message) != nil || !validEnvelope(message) || message.Type != "chat.attach" {
		return nil, message, errors.New("first message must be chat.attach")
	}
	payload, err := decodeAttachPayload(message.Payload)
	if err != nil {
		return nil, message, err
	}
	if !g.authenticated(payload.Token) {
		return nil, message, &gatewayError{code: "UNAUTHORIZED", message: "unauthorized"}
	}
	current, err := g.sessions.Get(payload.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, message, &gatewayError{code: "SESSION_NOT_FOUND", message: "session not found"}
	}
	if err != nil {
		return nil, message, err
	}
	if current.Mode != session.ModeChat {
		return nil, message, &gatewayError{code: "SESSION_MODE_MISMATCH", message: "session is not in chat mode"}
	}

	peer := &browserPeer{sessionID: payload.SessionID, agentID: current.HostID, conn: conn}
	g.add(peer)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	response, err := g.agents.SendCommand(ctx, message.RequestID, current.HostID, "chat.attach", "chat.attached", agentAttachPayload{SessionID: payload.SessionID})
	if err != nil {
		g.remove(peer)
		return nil, message, err
	}
	var agentAttached attachedPayload
	if err := json.Unmarshal(response, &agentAttached); err != nil || agentAttached.SessionID != payload.SessionID {
		g.remove(peer)
		return nil, message, errors.New("invalid chat.attached response")
	}
	replay, latestSequence, reset, err := g.store.Replay(payload.SessionID, payload.AfterSequence)
	if err != nil {
		g.remove(peer)
		return nil, message, err
	}
	attached, _ := newEnvelope("chat.attached", message.RequestID, attachedPayload{
		SessionID: payload.SessionID, Reset: reset, LatestSequence: latestSequence,
	})
	if err := peer.activate(attached, replay, latestSequence); err != nil {
		g.remove(peer)
		return nil, message, err
	}
	return peer, message, nil
}

func (g *Gateway) readBrowser(ctx context.Context, peer *browserPeer) {
	for {
		messageType, data, err := peer.conn.ReadMessage(time.Time{})
		if err != nil {
			return
		}
		if messageType != gorilla.TextMessage {
			continue
		}
		var message envelope
		if json.Unmarshal(data, &message) != nil || !validEnvelope(message) {
			g.writeError(peer.conn, "", "INVALID_MESSAGE", "invalid chat control message", false)
			continue
		}
		switch message.Type {
		case "chat.send":
			g.handleSend(ctx, peer, message)
		case "chat.stop":
			g.handleStop(ctx, peer, message)
		case "chat.commands.list":
			g.handleCommandsList(ctx, peer, message)
		case "chat.command":
			g.handleCommand(ctx, peer, message)
		case "chat.detach":
			var payload detachPayload
			if json.Unmarshal(message.Payload, &payload) != nil || payload.SessionID != peer.sessionID {
				g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "invalid chat.detach payload", false)
				continue
			}
			return
		default:
			g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "unsupported chat control message", false)
		}
	}
}

func (g *Gateway) handleSend(ctx context.Context, peer *browserPeer, message envelope) {
	var payload sendPayload
	if json.Unmarshal(message.Payload, &payload) != nil || payload.SessionID != peer.sessionID || payload.ClientMessageID == "" ||
		utf8.RuneCountInString(payload.Text) < 1 || utf8.RuneCountInString(payload.Text) > 32768 {
		g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "invalid chat.send payload", false)
		return
	}
	if err := g.validatePeerSession(peer); err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), false)
		return
	}
	commandCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := g.agents.SendCommand(commandCtx, message.RequestID, peer.agentID, "chat.send", "chat.send.accepted", payload)
	if err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), true)
		return
	}
	var accepted sendAcceptedPayload
	if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != peer.sessionID || accepted.ClientMessageID != payload.ClientMessageID {
		g.writeError(peer.conn, message.RequestID, "INVALID_AGENT_RESPONSE", "invalid chat.send.accepted response", false)
		return
	}
	acceptedMessage, _ := newEnvelope("chat.send.accepted", message.RequestID, accepted)
	_ = peer.conn.WriteJSON(time.Now().Add(5*time.Second), acceptedMessage)
}

func (g *Gateway) handleStop(ctx context.Context, peer *browserPeer, message envelope) {
	var payload stopPayload
	if json.Unmarshal(message.Payload, &payload) != nil || payload.SessionID != peer.sessionID {
		g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "invalid chat.stop payload", false)
		return
	}
	if err := g.validatePeerSession(peer); err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), false)
		return
	}
	commandCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := g.agents.SendCommand(commandCtx, message.RequestID, peer.agentID, "chat.stop", "chat.stop.accepted", payload)
	if err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), true)
		return
	}
	var accepted stopAcceptedPayload
	if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != peer.sessionID {
		g.writeError(peer.conn, message.RequestID, "INVALID_AGENT_RESPONSE", "invalid chat.stop.accepted response", false)
		return
	}
	acceptedMessage, _ := newEnvelope("chat.stop.accepted", message.RequestID, accepted)
	_ = peer.conn.WriteJSON(time.Now().Add(5*time.Second), acceptedMessage)
}

func (g *Gateway) handleCommandsList(ctx context.Context, peer *browserPeer, message envelope) {
	var payload commandsListPayload
	if json.Unmarshal(message.Payload, &payload) != nil || payload.SessionID != peer.sessionID {
		g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "invalid chat.commands.list payload", false)
		return
	}
	if err := g.validatePeerSession(peer); err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), false)
		return
	}
	commandCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := g.agents.SendCommand(commandCtx, message.RequestID, peer.agentID, "chat.commands.list", "chat.commands.list.result", payload)
	if err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), true)
		return
	}
	var result commandsListResultPayload
	if err := json.Unmarshal(response, &result); err != nil || result.SessionID != peer.sessionID || result.Commands == nil || result.Models == nil {
		g.writeError(peer.conn, message.RequestID, "INVALID_AGENT_RESPONSE", "invalid chat.commands.list.result response", false)
		return
	}
	resultMessage, _ := newEnvelope("chat.commands.list.result", message.RequestID, result)
	_ = peer.conn.WriteJSON(time.Now().Add(5*time.Second), resultMessage)
}

func (g *Gateway) handleCommand(ctx context.Context, peer *browserPeer, message envelope) {
	var payload commandPayload
	if json.Unmarshal(message.Payload, &payload) != nil || payload.SessionID != peer.sessionID || payload.ClientCommandID == "" ||
		payload.Name == "" || !objectPayload(payload.Arguments) {
		g.writeError(peer.conn, message.RequestID, "INVALID_MESSAGE", "invalid chat.command payload", false)
		return
	}
	if err := g.validatePeerSession(peer); err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), false)
		return
	}
	commandCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	response, err := g.agents.SendCommand(commandCtx, message.RequestID, peer.agentID, "chat.command", "chat.command.accepted", payload)
	if err != nil {
		g.writeError(peer.conn, message.RequestID, errorCode(err), err.Error(), true)
		return
	}
	var accepted commandAcceptedPayload
	if err := json.Unmarshal(response, &accepted); err != nil || !accepted.Accepted || accepted.SessionID != peer.sessionID ||
		accepted.ClientCommandID != payload.ClientCommandID {
		g.writeError(peer.conn, message.RequestID, "INVALID_AGENT_RESPONSE", "invalid chat.command.accepted response", false)
		return
	}
	acceptedMessage, _ := newEnvelope("chat.command.accepted", message.RequestID, accepted)
	_ = peer.conn.WriteJSON(time.Now().Add(5*time.Second), acceptedMessage)
}

func (g *Gateway) HandleAgentChatEvent(agentID string, payload json.RawMessage) error {
	g.eventMu.Lock()
	defer g.eventMu.Unlock()

	var event Event
	if err := json.Unmarshal(payload, &event); err != nil || event.EventID == "" || event.SessionID == "" || !event.Type.Valid() || event.Timestamp.IsZero() || !objectPayload(event.Payload) {
		return errors.New("invalid chat.event payload")
	}
	event.Sequence = 0
	current, err := g.sessions.Get(event.SessionID)
	if err != nil || current.HostID != agentID {
		return errors.New("chat session host ownership mismatch")
	}
	if current.Mode != session.ModeChat {
		return errors.New("chat event rejected because session is not in chat mode")
	}
	stored, _, err := g.store.Append(event)
	if err != nil {
		return err
	}
	message, err := newEnvelope("chat.event", "", stored)
	if err != nil {
		return err
	}
	for peer := range g.peers(stored.SessionID) {
		if peer.agentID != agentID {
			continue
		}
		if err := peer.write(stored.Sequence, message); err != nil {
			g.remove(peer)
			peer.close()
		}
	}
	return nil
}

func (g *Gateway) CloseSession(sessionID, code, message string) {
	peers := g.peers(sessionID)
	g.mu.Lock()
	delete(g.attachments, sessionID)
	g.mu.Unlock()
	for peer := range peers {
		g.writeError(peer.conn, "", code, message, false)
		peer.close()
	}
}

func (g *Gateway) AgentDisconnected(agentID string) {
	g.mu.Lock()
	peers := make(map[*browserPeer]struct{})
	for sessionID, sessionPeers := range g.attachments {
		for peer := range sessionPeers {
			if peer.agentID == agentID {
				peers[peer] = struct{}{}
				delete(sessionPeers, peer)
			}
		}
		if len(sessionPeers) == 0 {
			delete(g.attachments, sessionID)
		}
	}
	g.mu.Unlock()
	for peer := range peers {
		peer.close()
	}
}

func (g *Gateway) validatePeerSession(peer *browserPeer) error {
	current, err := g.sessions.Get(peer.sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return &gatewayError{code: "SESSION_NOT_FOUND", message: "session not found"}
	}
	if err != nil {
		return err
	}
	if current.HostID != peer.agentID {
		return &gatewayError{code: "SESSION_HOST_MISMATCH", message: "session host ownership mismatch"}
	}
	if current.Mode != session.ModeChat {
		return &gatewayError{code: "SESSION_MODE_MISMATCH", message: "session is not in chat mode"}
	}
	return nil
}

func (g *Gateway) add(peer *browserPeer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	peers := g.attachments[peer.sessionID]
	if peers == nil {
		peers = make(map[*browserPeer]struct{})
		g.attachments[peer.sessionID] = peers
	}
	peers[peer] = struct{}{}
}

func (g *Gateway) peers(sessionID string) map[*browserPeer]struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	peers := make(map[*browserPeer]struct{}, len(g.attachments[sessionID]))
	for peer := range g.attachments[sessionID] {
		peers[peer] = struct{}{}
	}
	return peers
}

func (g *Gateway) disconnect(peer *browserPeer) {
	g.remove(peer)
	peer.close()
}

func (g *Gateway) remove(peer *browserPeer) {
	g.mu.Lock()
	defer g.mu.Unlock()
	peers := g.attachments[peer.sessionID]
	delete(peers, peer)
	if len(peers) == 0 {
		delete(g.attachments, peer.sessionID)
	}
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

func (p *browserPeer) activate(attached envelope, replay []Event, latestSequence uint64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("browser chat connection is closed")
	}
	if err := p.conn.WriteJSON(time.Now().Add(5*time.Second), attached); err != nil {
		return err
	}
	for _, event := range replay {
		message, err := newEnvelope("chat.event", "", event)
		if err != nil {
			return err
		}
		if err := p.conn.WriteJSON(time.Now().Add(5*time.Second), message); err != nil {
			return err
		}
	}
	p.lastSequence = latestSequence
	sort.Slice(p.pending, func(i, j int) bool { return p.pending[i].sequence < p.pending[j].sequence })
	pending := p.pending
	p.pending = nil
	p.pendingBytes = 0
	for _, event := range pending {
		if event.sequence <= p.lastSequence {
			continue
		}
		if err := p.conn.WriteJSON(time.Now().Add(5*time.Second), event.message); err != nil {
			return err
		}
		p.lastSequence = event.sequence
	}
	p.ready = true
	return nil
}

func (p *browserPeer) write(sequence uint64, message envelope) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("browser chat connection is closed")
	}
	if !p.ready {
		if p.pendingBytes+len(message.Payload) > maxPendingBytes {
			return errors.New("browser chat pending event limit exceeded")
		}
		p.pending = append(p.pending, pendingEvent{sequence: sequence, message: message})
		p.pendingBytes += len(message.Payload)
		return nil
	}
	if sequence <= p.lastSequence {
		return nil
	}
	if err := p.conn.WriteJSON(time.Now().Add(5*time.Second), message); err != nil {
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

func objectPayload(payload json.RawMessage) bool {
	trimmed := bytes.TrimSpace(payload)
	if len(trimmed) < 2 || trimmed[0] != '{' {
		return false
	}
	var value map[string]any
	return json.Unmarshal(trimmed, &value) == nil
}

func errorCode(err error) string {
	var gatewayErr *gatewayError
	if errors.As(err, &gatewayErr) {
		return gatewayErr.code
	}
	var commandErr interface {
		error
		ErrorCode() string
	}
	if errors.As(err, &commandErr) {
		return commandErr.ErrorCode()
	}
	if err.Error() == "invalid chat.attach payload" {
		return "INVALID_MESSAGE"
	}
	return "CHAT_COMMAND_FAILED"
}
