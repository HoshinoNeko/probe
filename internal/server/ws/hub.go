package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hoshinoneko/probe/internal/server/state"
)

type client struct {
	conn     *websocket.Conn
	isAdmin  bool
	currency string
	send     chan []byte
}

type Hub struct {
	state    *state.Manager
	upgrader websocket.Upgrader

	mu      sync.RWMutex
	clients map[*client]struct{}
}

func NewHub(stateMgr *state.Manager, allowedOrigins []string) *Hub {
	h := &Hub{
		state:   stateMgr,
		clients: make(map[*client]struct{}),
	}
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:    1024,
		WriteBufferSize:   16384,
		EnableCompression: true,
		CheckOrigin: func(r *http.Request) bool {
			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if len(allowedOrigins) == 0 {
				if origin == "" {
					return true
				}
				u, err := url.Parse(origin)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					return false
				}
				return strings.EqualFold(u.Host, r.Host)
			}
			for _, o := range allowedOrigins {
				o = strings.TrimSpace(o)
				if o == "" {
					continue
				}
				if o == "*" || strings.EqualFold(o, origin) {
					return true
				}
			}
			return false
		},
	}
	return h
}

func (h *Hub) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.broadcast()
			}
		}
	}()
}

// BroadcastNow immediately pushes updated snapshots (e.g. after visibility or node changes).
func (h *Hub) BroadcastNow() {
	h.broadcast()
}

func (h *Hub) broadcast() {
	h.mu.RLock()
	if len(h.clients) == 0 {
		h.mu.RUnlock()
		return
	}
	clients := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		clients = append(clients, c)
	}
	h.mu.RUnlock()

	type cacheKey struct {
		isAdmin  bool
		currency string
	}
	encoded := make(map[cacheKey][]byte)

	for _, c := range clients {
		key := cacheKey{isAdmin: c.isAdmin, currency: c.currency}
		data, ok := encoded[key]
		if !ok {
			snap := h.state.BuildSnapshot(c.isAdmin, c.currency)
			b, err := json.Marshal(map[string]any{
				"type": "snapshot",
				"data": snap,
			})
			if err != nil {
				continue
			}
			data = b
			encoded[key] = data
		}
		select {
		case c.send <- data:
		default:
			// Slow consumer: drop frame rather than blocking hub
		}
	}
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request, isAdmin bool, currency string) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{
		conn:     conn,
		isAdmin:  isAdmin,
		currency: strings.ToUpper(strings.TrimSpace(currency)),
		send:     make(chan []byte, 8),
	}

	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	// Immediately send initial full snapshot
	snap := h.state.BuildSnapshot(c.isAdmin, c.currency)
	if b, err := json.Marshal(map[string]any{"type": "snapshot", "data": snap}); err == nil {
		c.send <- b
	}

	go h.writePump(c)
	h.readPump(c)
}

func (h *Hub) readPump(c *client) {
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		close(c.send)
		_ = c.conn.Close()
	}()
	c.conn.SetReadLimit(2048)
	_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		_ = c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		return nil
	})
	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			break
		}
		var req struct {
			Type     string `json:"type"`
			Currency string `json:"currency"`
		}
		if json.Unmarshal(msg, &req) == nil && req.Type == "set_currency" && req.Currency != "" {
			h.mu.Lock()
			c.currency = strings.ToUpper(strings.TrimSpace(req.Currency))
			h.mu.Unlock()
			snap := h.state.BuildSnapshot(c.isAdmin, c.currency)
			if b, err := json.Marshal(map[string]any{"type": "snapshot", "data": snap}); err == nil {
				select {
				case c.send <- b:
				default:
				}
			}
		}
	}
}

func (h *Hub) writePump(c *client) {
	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				slog.Debug("ws write failed", "err", err)
				return
			}
		case <-pingTicker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
