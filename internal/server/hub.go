package server

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/AlexxxTr/agentic-tic-tac-toe/internal/store"
)

const (
	wsSendBuffer   = 8 // queued messages per connection before it is dropped as too slow
	wsWriteTimeout = 5 * time.Second
	wsPingEvery    = 25 * time.Second
)

// client is one live websocket connection of a player.
type client struct {
	role string
	send chan []byte
	done chan struct{} // closed when the client is removed from the hub
	once sync.Once
}

func (c *client) close() { c.once.Do(func() { close(c.done) }) }

// hub tracks the live connections of every game (single process, in memory).
type hub struct {
	mu      sync.Mutex
	games   map[string]map[*client]struct{}
	closed  bool
	handler sync.WaitGroup // running serveWS handlers
}

func newHub() *hub { return &hub{games: make(map[string]map[*client]struct{})} }

// register adds a connection for gameID; it returns nil once the hub is closed.
func (h *hub) register(gameID, role string) *client {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil
	}
	c := &client{role: role, send: make(chan []byte, wsSendBuffer), done: make(chan struct{})}
	if h.games[gameID] == nil {
		h.games[gameID] = make(map[*client]struct{})
	}
	h.games[gameID][c] = struct{}{}
	h.handler.Add(1)
	return c
}

func (h *hub) unregister(gameID string, c *client) {
	h.mu.Lock()
	delete(h.games[gameID], c)
	if len(h.games[gameID]) == 0 {
		delete(h.games, gameID)
	}
	h.mu.Unlock()
	c.close()
	h.handler.Done()
}

// broadcast queues render(role) for every connection of gameID. It never
// blocks: a connection whose queue is full is dropped (the client reconnects
// and is resynced on connect).
func (h *hub) broadcast(gameID string, render func(role string) ([]byte, error)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cache := map[string][]byte{}
	for c := range h.games[gameID] {
		msg, ok := cache[c.role]
		if !ok {
			var err error
			if msg, err = render(c.role); err != nil {
				continue
			}
			cache[c.role] = msg
		}
		select {
		case c.send <- msg:
		default:
			c.close()
		}
	}
}

// close drops every connection, waits for their handlers to return and
// refuses new ones.
func (h *hub) close() {
	h.mu.Lock()
	h.closed = true
	for _, cs := range h.games {
		for c := range cs {
			c.close()
		}
	}
	h.mu.Unlock()
	h.handler.Wait()
}

// Close disconnects all websocket clients. Call it on shutdown.
func (s *Server) Close() { s.hub.close() }

// renderOOB renders the board for role as an out-of-band swap fragment.
func (s *Server) renderOOB(g store.Game, role string) ([]byte, error) {
	v, err := newBoardView(g, role)
	if err != nil {
		return nil, err
	}
	v.OOB = true
	var buf bytes.Buffer
	if err := s.pages["game"].ExecuteTemplate(&buf, "board", v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// broadcast pushes the latest state of gameID to all its connected players,
// each seeing the board from their own seat. Call it after any state change.
func (s *Server) broadcast(ctx context.Context, gameID string) {
	g, err := s.store.GetGame(ctx, gameID)
	if err != nil {
		s.logger.Error("broadcast: get game", "game", gameID, "err", err)
		return
	}
	s.hub.broadcast(gameID, func(role string) ([]byte, error) {
		b, err := s.renderOOB(g, role)
		if err != nil {
			s.logger.Error("broadcast: render", "game", gameID, "err", err)
		}
		return b, err
	})
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, ok := s.gameSession(w, r, id, s.opts.Now())
	if !ok {
		return
	}
	c := s.hub.register(id, sess.Role)
	if c == nil {
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	defer s.hub.unregister(id, c)

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept already replied
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := conn.CloseRead(r.Context()) // cancelled when the peer goes away

	// Resync right away: anything that happened since the page was rendered
	// (or while the client was reconnecting) is delivered now.
	if g, err := s.store.GetGame(ctx, id); err == nil {
		if msg, err := s.renderOOB(g, sess.Role); err == nil {
			select {
			case c.send <- msg:
			default:
			}
		}
	}

	ping := time.NewTicker(wsPingEvery)
	defer ping.Stop()
	for {
		select {
		case msg := <-c.send:
			if !s.write(ctx, conn, websocket.MessageText, msg) {
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		case <-c.done:
			_ = conn.Close(websocket.StatusGoingAway, "bye")
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) write(ctx context.Context, conn *websocket.Conn, typ websocket.MessageType, msg []byte) bool {
	wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	return conn.Write(wctx, typ, msg) == nil
}
