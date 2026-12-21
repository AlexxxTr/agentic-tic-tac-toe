package server

import (
	"bytes"
	"cmp"
	"context"
	"errors"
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
	// maxWSPerSession caps concurrent connections of one session per game
	// (a few tabs and reconnects are normal, thousands are not).
	maxWSPerSession = 8
)

// client is one live websocket connection of a player.
type client struct {
	session string // session ID; the seat (role) is resolved at send time since rematches swap seats
	share   string // invite link as this client sees the host
	send    chan []byte
	done    chan struct{} // closed when the client is removed from the hub
	once    sync.Once
	mu      sync.Mutex
	why     string // reason the connection ended; set by the first close
}

// close ends the connection; the first call records why (for the log).
func (c *client) close(why string) {
	c.once.Do(func() {
		c.mu.Lock()
		c.why = why
		c.mu.Unlock()
		close(c.done)
	})
}

// reason returns why the connection ended, or "client closed" if no close
// reason was recorded (the peer went away).
func (c *client) reason() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cmp.Or(c.why, "client closed")
}

// hub tracks the live connections of every game (single process, in memory).
type hub struct {
	mu      sync.Mutex
	games   map[string]map[*client]struct{}
	closed  bool
	handler sync.WaitGroup // running serveWS handlers
}

func newHub() *hub { return &hub{games: make(map[string]map[*client]struct{})} }

var (
	errHubClosed    = errors.New("hub closed")
	errTooManyConns = errors.New("too many connections for this session")
)

// register adds a connection for gameID. It fails once the hub is closed or
// when the session already holds maxWSPerSession connections to the game.
func (h *hub) register(gameID, session, share string) (*client, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, errHubClosed
	}
	n := 0
	for c := range h.games[gameID] {
		if c.session == session {
			n++
		}
	}
	if n >= maxWSPerSession {
		return nil, errTooManyConns
	}
	c := &client{session: session, share: share, send: make(chan []byte, wsSendBuffer), done: make(chan struct{})}
	if h.games[gameID] == nil {
		h.games[gameID] = make(map[*client]struct{})
	}
	h.games[gameID][c] = struct{}{}
	h.handler.Add(1)
	return c, nil
}

func (h *hub) unregister(gameID string, c *client) {
	h.mu.Lock()
	delete(h.games[gameID], c)
	if len(h.games[gameID]) == 0 {
		delete(h.games, gameID)
	}
	h.mu.Unlock()
	c.close("")
	h.handler.Done()
}

// broadcast queues render(session) for every connection of gameID. It never
// blocks: a connection whose queue is full is dropped (the client reconnects
// and is resynced on connect); the dropped connections are returned. render
// is called under the hub lock.
func (h *hub) broadcast(gameID string, render func(c *client) ([]byte, error)) (dropped []*client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.games[gameID] {
		msg, err := render(c)
		if err != nil {
			continue
		}
		select {
		case c.send <- msg:
		default:
			c.close("client dropped")
			dropped = append(dropped, c)
		}
	}
	return dropped
}

// dropGames disconnects every connection of the given (deleted) games.
func (h *hub) dropGames(gameIDs []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, id := range gameIDs {
		for c := range h.games[id] {
			c.close("game deleted")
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
			c.close("server shutdown")
		}
	}
	h.mu.Unlock()
	h.handler.Wait()
}

// Close stops the cleanup job and disconnects all websocket clients. Call it
// on shutdown.
func (s *Server) Close() {
	if s.stop != nil {
		s.stop()
	}
	s.bg.Wait()
	s.hub.close()
}

func (s *Server) cleanupLoop(ctx context.Context, every time.Duration) {
	defer s.bg.Done()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.cleanup(ctx)
		}
	}
}

// cleanup deletes expired sessions and idle games and disconnects the
// websocket clients of the deleted games.
func (s *Server) cleanup(ctx context.Context) {
	gameIDs, sessions, err := s.store.DeleteExpired(ctx, s.opts.Now(), s.opts.IdleTimeout)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error("cleanup", "err", err)
		}
		return
	}
	s.hub.dropGames(gameIDs)
	if len(gameIDs) > 0 || sessions > 0 {
		s.logger.Info("cleanup", "games", len(gameIDs), "sessions", sessions, "game_ids", gameIDs)
	}
}

// renderOOB renders the board for role as an out-of-band swap fragment.
func (s *Server) renderOOB(g store.Game, role, shareURL string) ([]byte, error) {
	v, err := newBoardView(g, role, shareURL)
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
		s.log(ctx).Error("broadcast: get game", "game_id", gameID, "err", err)
		return
	}
	type key struct{ role, share string }
	cache := map[key][]byte{}
	dropped := s.hub.broadcast(gameID, func(c *client) ([]byte, error) {
		role := roleOf(g, c.session)
		if role == "" {
			return nil, store.ErrNotFound // no longer seated here
		}
		k := key{role, c.share}
		if b, ok := cache[k]; ok {
			return b, nil
		}
		b, err := s.renderOOB(g, role, c.share)
		if err != nil {
			s.log(ctx).Error("broadcast: render", "game_id", gameID, "err", err)
			return nil, err
		}
		cache[k] = b
		return b, nil
	})
	for _, c := range dropped {
		s.log(ctx).Warn("ws client dropped", "game_id", gameID, "session", sessionTag(c.session),
			"role", roleOf(g, c.session))
	}
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, ok := s.gameSession(w, r, id, s.opts.Now())
	if !ok {
		return
	}
	c, err := s.hub.register(id, sess.ID, shareURL(r, id))
	if errors.Is(err, errTooManyConns) {
		s.log(r.Context()).Warn("ws rejected", "game_id", id, "session", sessionTag(sess.ID),
			"reason", "too_many_connections", "limit", maxWSPerSession)
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	if err != nil {
		http.Error(w, "shutting down", http.StatusServiceUnavailable)
		return
	}
	defer s.hub.unregister(id, c)

	// The connection is long-lived: lift the server's read/write deadlines
	// explicitly (net/http also clears them on Hijack; this keeps it true
	// even if Accept ever stops hijacking).
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept already replied
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := conn.CloseRead(r.Context()) // cancelled when the peer goes away
	log := s.log(r.Context())
	start := time.Now()

	// Resync right away: anything that happened since the page was rendered
	// (or while the client was reconnecting) is delivered now.
	role := sess.Role
	g, err := s.store.GetGame(ctx, id)
	if err == nil {
		role = cmp.Or(roleOf(g, sess.ID), sess.Role)
	}
	log.Info("ws connected", "game_id", id, "session", sessionTag(sess.ID), "role", role)
	if err == nil {
		if msg, err := s.renderOOB(g, role, c.share); err == nil {
			select {
			case c.send <- msg:
			default:
			}
		}
	}
	defer func() {
		log.Info("ws disconnected", "game_id", id, "session", sessionTag(sess.ID), "role", role,
			"duration_ms", time.Since(start).Milliseconds(), "reason", c.reason())
	}()

	ping := time.NewTicker(wsPingEvery)
	defer ping.Stop()
	for {
		select {
		case msg := <-c.send:
			if err := s.write(ctx, conn, websocket.MessageText, msg); err != nil {
				c.close("error: " + err.Error())
				return
			}
		case <-ping.C:
			pctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				c.close("error: " + err.Error())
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

func (s *Server) write(ctx context.Context, conn *websocket.Conn, typ websocket.MessageType, msg []byte) error {
	wctx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	return conn.Write(wctx, typ, msg)
}

// roleOf returns the seat the session currently holds in g ("" if none).
func roleOf(g store.Game, sessionID string) string {
	switch sessionID {
	case "":
		return ""
	case g.XSession:
		return "X"
	case g.OSession:
		return "O"
	}
	return ""
}
