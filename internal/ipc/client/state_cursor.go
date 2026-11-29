package client

import "sidravia/internal/ipc/contract"

type sessionCursor struct {
	revision        uint64
	cleanupRequired bool
}

// One cursor belongs to one subscription. A reconnect seeds a new cursor from
// the new bootstrap, even when that daemon uses lower revisions.
type stateCursor struct {
	sessions map[string]sessionCursor
	removed  map[string]struct{}
	network  uint64
}

func newStateCursor(bootstrap contract.StateBootstrap) stateCursor {
	cursor := stateCursor{
		sessions: make(map[string]sessionCursor, len(bootstrap.Sessions.Sessions)),
		removed:  make(map[string]struct{}),
		network:  bootstrap.Network.Revision,
	}
	for _, session := range bootstrap.Sessions.Sessions {
		cursor.sessions[session.AuthenticationSessionID] = sessionCursor{revision: session.Revision}
	}
	for _, id := range bootstrap.Sessions.CleanupRequiredSessionIDs {
		value := cursor.sessions[id]
		value.cleanupRequired = true
		cursor.sessions[id] = value
	}
	return cursor
}

// advance only receives events validated by DecodeStateEvent. Cleanup can
// change at the same actor revision. Removal is terminal within a stream.
func (c *stateCursor) advance(event contract.StateEvent) (bool, error) {
	switch event.Method {
	case contract.EventMethodSessionChanged:
		change := event.SessionChanged
		id := change.Session.AuthenticationSessionID
		if _, removed := c.removed[id]; removed {
			return false, nil
		}
		next := sessionCursor{revision: change.Session.Revision, cleanupRequired: change.CleanupRequired}
		old, found := c.sessions[id]
		if found && (next.revision < old.revision || next == old) {
			return false, nil
		}
		if !found && len(c.sessions)+1 >= contract.StateResourceCapacity {
			return false, contract.ErrStateResourceCapacity
		}
		c.sessions[id] = next
	case contract.EventMethodSessionRemoved:
		remove := event.SessionRemoved
		id := remove.SessionID
		if _, removed := c.removed[id]; removed || remove.Revision < c.sessions[id].revision {
			return false, nil
		}
		if len(c.removed) >= contract.StateResourceCapacity {
			return false, contract.ErrStateResourceCapacity
		}
		delete(c.sessions, id)
		c.removed[id] = struct{}{}
	case contract.EventMethodNetworkChanged:
		if event.NetworkChanged.Revision <= c.network {
			return false, nil
		}
		c.network = event.NetworkChanged.Revision
	}
	return true, nil
}
