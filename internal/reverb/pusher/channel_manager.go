package pusher

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Each gateway has one application and each socket one personal channel.
// Indexing by member avoids walking every channel when one device logs out.
type ChannelManager struct {
	mu             sync.RWMutex
	channels       map[channelKey]*Channel
	sockets        map[string]*membership
	members        map[memberKey]*membership
	private        map[string]map[string]*Channel // socket -> additional signed subscriptions
	changes        map[string]bool                // personal channel changes since the last Redis sync
	PrivateChannel func(ctx context.Context, channel, personal, memberID string) bool
}

type channelKey struct{ app, name string }
type memberKey struct{ app, id string }
type membership struct {
	channel *Channel
	member  memberKey
	sockets map[string]Connection
}

func NewChannelManager() *ChannelManager {
	return &ChannelManager{
		channels: make(map[channelKey]*Channel), sockets: make(map[string]*membership),
		members: make(map[memberKey]*membership), private: make(map[string]map[string]*Channel),
	}
}

func (m *ChannelManager) findOrCreate(key channelKey) *Channel {
	ch := m.channels[key]
	if ch == nil {
		ch = newChannel(key.app, key.name)
		m.channels[key] = ch
	}
	return ch
}

func (m *ChannelManager) FindOrCreate(appID, name string) *Channel {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.findOrCreate(channelKey{appID, name})
}

func (m *ChannelManager) Find(appID, name string) *Channel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.channels[channelKey{appID, name}]
}

// join and leave update the indexes and subscription together. Signature
// verification and the host's session lookup run before taking the lock.
func (m *ChannelManager) join(name string, sub *subscriber) (*Channel, string, string, string, *authError) {
	m.mu.Lock()
	defer m.mu.Unlock()
	conn := sub.conn
	key := channelKey{conn.App().ID, name}
	member := memberKey{key.app, sub.userID}
	if prev := m.sockets[conn.ID()]; prev != nil && (prev.channel.name != name || prev.member != member) {
		return nil, "", "", "", &authError{4009, "Already subscribed to another session"}
	}
	binding := m.members[member]
	if binding != nil && binding.channel.name != name {
		return nil, "", "", "", &authError{4009, "Session does not belong to this channel"}
	}
	if m.changes != nil && m.channels[key] == nil {
		m.changes[name] = true
	}
	ch := m.findOrCreate(key)
	if binding == nil {
		binding = &membership{channel: ch, member: member, sockets: make(map[string]Connection)}
		if sub.userID != "" {
			m.members[member] = binding
		}
	}
	binding.sockets[conn.ID()] = conn
	m.sockets[conn.ID()] = binding
	success, cached, broadcast := ch.subscribe(sub)
	return ch, success, cached, broadcast, nil
}

// The Pusher private grant signs the socket and channel, not a user ID.
// Authorize against the current personal binding, without holding the lock during I/O.
func (m *ChannelManager) joinPrivate(ctx context.Context, name string, sub *subscriber, validate ValidateSession) string {
	id := sub.conn.ID()
	m.mu.RLock()
	b := m.sockets[id]
	m.mu.RUnlock()
	if b == nil || m.PrivateChannel == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	personal := strings.TrimPrefix(b.channel.name, "presence-")
	if !validate(ctx, personal, b.member.id) || !m.PrivateChannel(ctx, strings.TrimPrefix(name, "private-"), personal, b.member.id) {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sockets[id] != b || ctx.Err() != nil {
		return ""
	}
	if m.private[id] == nil {
		m.private[id] = make(map[string]*Channel)
	}
	ch := m.findOrCreate(channelKey{b.member.app, name})
	m.private[id][name] = ch
	success, _, _ := ch.subscribe(sub)
	return success
}

// Leaving the personal channel also revokes its private subscriptions.
func (m *ChannelManager) Leave(conn Connection, name string) {
	m.mu.Lock()
	current := m.sockets[conn.ID()]
	if current == nil {
		m.mu.Unlock()
		return
	}
	all := name == "" || current.channel.name == name
	extras := m.private[conn.ID()]
	for n, ch := range extras {
		if all || n == name {
			delete(extras, n)
			if _, empty := ch.Unsubscribe(conn); empty {
				delete(m.channels, channelKey{ch.appID, n})
			}
		}
	}
	if len(extras) == 0 {
		delete(m.private, conn.ID())
	}
	if !all {
		m.mu.Unlock()
		return
	}
	ch := current.channel
	delete(m.sockets, conn.ID())
	delete(current.sockets, conn.ID())
	if len(current.sockets) == 0 {
		delete(m.members, current.member)
	}
	msg, empty := ch.Unsubscribe(conn)
	if empty {
		delete(m.channels, channelKey{ch.appID, ch.name})
		if m.changes != nil {
			m.changes[ch.name] = false
		}
	}
	m.mu.Unlock()
	if msg != "" {
		ch.BroadcastInternal(msg, conn.ID())
	}
}

// PresenceDelta tracks the first socket in and the last socket out, regardless
// of how many sessions or tabs share the authenticated personal channel.
func (m *ChannelManager) PresenceDelta(full bool) (joined, left []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if full {
		for key, ch := range m.channels {
			if ch.kind == kindPresence {
				joined = append(joined, key.name)
			}
		}
		m.changes = make(map[string]bool)
		return
	}
	for name, present := range m.changes {
		if present {
			joined = append(joined, name)
		} else {
			left = append(left, name)
		}
	}
	clear(m.changes)
	return
}

func (m *ChannelManager) All(appID string) []*Channel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*Channel, 0, len(m.channels))
	for key, ch := range m.channels {
		if key.app == appID {
			out = append(out, ch)
		}
	}
	return out
}

func (m *ChannelManager) Count() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total := len(m.sockets)
	for _, channels := range m.private {
		total += len(channels)
	}
	return total
}

func (m *ChannelManager) Terminate(appID, memberID string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if binding := m.members[memberKey{appID, memberID}]; binding != nil {
		for _, c := range binding.sockets {
			c.Disconnect()
		}
	}
}

type ValidateSession func(ctx context.Context, channel, memberID string) bool

// Recheck takes a snapshot per session, not per tab. Host lookups never
// hold the manager lock. Limit concurrent calls during large reconnects.
func (m *ChannelManager) Recheck(ctx context.Context, validate ValidateSession, resync bool) {
	m.mu.RLock()
	sessions := make([]*membership, 0, len(m.members))
	for _, b := range m.members {
		sessions = append(sessions, b)
	}
	m.mu.RUnlock()

	work := make(chan *membership)
	var workers sync.WaitGroup
	for range min(8, len(sessions)) {
		workers.Go(func() {
			for b := range work {
				name := b.channel.name
				valid := validate(ctx, strings.TrimPrefix(name, "presence-"), b.member.id)
				if ctx.Err() != nil {
					return
				}
				if !valid {
					m.Terminate(b.member.app, b.member.id)
					continue
				}
				if m.PrivateChannel != nil {
					m.mu.RLock()
					extras := make(map[string][]Connection)
					for id, c := range b.sockets {
						for n := range m.private[id] {
							extras[n] = append(extras[n], c)
						}
					}
					m.mu.RUnlock()
					for n, sockets := range extras {
						check, cancel := context.WithTimeout(ctx, 5*time.Second)
						ok := m.PrivateChannel(check, strings.TrimPrefix(n, "private-"), strings.TrimPrefix(name, "presence-"), b.member.id)
						cancel()
						if !ok {
							for _, c := range sockets {
								m.Leave(c, n)
								c.Send(formatEventMessage("realtime.closed", "{}", n))
							}
						}
					}
				}
				if resync {
					frame := formatEventMessage("realtime.resync", "{}", name)
					m.mu.RLock()
					for _, conn := range b.sockets {
						conn.Send(frame)
					}
					m.mu.RUnlock()
				}
			}
		})
	}
	defer workers.Wait()
	defer close(work)
	for _, b := range sessions {
		select {
		case <-ctx.Done():
			return
		case work <- b:
		}
	}
}
