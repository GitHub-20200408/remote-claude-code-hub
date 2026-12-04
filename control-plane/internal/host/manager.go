package host

import (
	"sort"
	"sync"
	"time"
)

type Status string

const (
	StatusOnline  Status = "online"
	StatusOffline Status = "offline"
)

type Host struct {
	ID           string    `json:"id"`
	AgentID      string    `json:"agent_id"`
	Hostname     string    `json:"hostname"`
	OS           string    `json:"os"`
	Architecture string    `json:"architecture"`
	AgentVersion string    `json:"agent_version"`
	Status       Status    `json:"status"`
	LastSeenAt   time.Time `json:"last_seen_at"`
	RegisteredAt time.Time `json:"registered_at"`
}

type Registration struct {
	AgentID      string
	AgentVersion string
	Hostname     string
	OS           string
	Architecture string
}

type entry struct {
	host         Host
	connectionID uint64
}

type Manager struct {
	mu               sync.RWMutex
	hosts            map[string]entry
	nextConnectionID uint64
}

func NewManager() *Manager {
	return &Manager{hosts: make(map[string]entry)}
}

func (m *Manager) Register(registration Registration) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.nextConnectionID++
	now := time.Now().UTC()
	registeredAt := now
	if previous, ok := m.hosts[registration.AgentID]; ok {
		registeredAt = previous.host.RegisteredAt
	}
	m.hosts[registration.AgentID] = entry{
		host: Host{
			ID:           registration.AgentID,
			AgentID:      registration.AgentID,
			Hostname:     registration.Hostname,
			OS:           registration.OS,
			Architecture: registration.Architecture,
			AgentVersion: registration.AgentVersion,
			Status:       StatusOnline,
			LastSeenAt:   now,
			RegisteredAt: registeredAt,
		},
		connectionID: m.nextConnectionID,
	}
	return m.nextConnectionID
}

func (m *Manager) Heartbeat(agentID string, connectionID uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	current, ok := m.hosts[agentID]
	if !ok || current.connectionID != connectionID {
		return false
	}
	current.host.Status = StatusOnline
	current.host.LastSeenAt = time.Now().UTC()
	m.hosts[agentID] = current
	return true
}

func (m *Manager) Offline(agentID string, connectionID uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()

	current, ok := m.hosts[agentID]
	if !ok || current.connectionID != connectionID {
		return
	}
	current.host.Status = StatusOffline
	m.hosts[agentID] = current
}

func (m *Manager) Get(agentID string) (Host, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	current, ok := m.hosts[agentID]
	return current.host, ok
}

func (m *Manager) List() []Host {
	m.mu.RLock()
	defer m.mu.RUnlock()

	hosts := make([]Host, 0, len(m.hosts))
	for _, current := range m.hosts {
		hosts = append(hosts, current.host)
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].ID < hosts[j].ID })
	return hosts
}
