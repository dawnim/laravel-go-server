package pusher

import "sync/atomic"

// Cumulative counters. Monitoring can calculate deltas at its own cadence.
type Metrics struct {
	ConnectionsOpened atomic.Uint64
	ConnectionsClosed atomic.Uint64
	MessagesReceived  atomic.Uint64
	MessagesSent      atomic.Uint64
	BytesSent         atomic.Uint64
	FanOut            atomic.Uint64
	SlowConnections   atomic.Uint64
	PublishFailures   atomic.Uint64
}

func (m *Metrics) ConnectionOpened()         { m.ConnectionsOpened.Add(1) }
func (m *Metrics) ConnectionClosed()         { m.ConnectionsClosed.Add(1) }
func (m *Metrics) MessageReceived()          { m.MessagesReceived.Add(1) }
func (m *Metrics) MessageSent(n int)         { m.MessagesSent.Add(1); m.BytesSent.Add(uint64(n)) }
func (m *Metrics) BroadcastDispatched(n int) { m.FanOut.Add(uint64(n)) }
