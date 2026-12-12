package vpn

// Event carries no addresses, credentials, raw errors or application data.
type Event struct{ Name, State, Reason string }

// Observe installs an optional bounded telemetry sink. A slow reader cannot
// stall a connection, and status snapshots remain authoritative.
func (m *Manager) Observe(sink chan<- Event) {
	m.mu.Lock()
	m.events = sink
	m.mu.Unlock()
}

func (m *Manager) emitLocked(name string, e *sessionEntry) {
	if m.events == nil {
		return
	}
	select {
	case m.events <- Event{name, e.state, e.reason}:
	default:
	}
}
