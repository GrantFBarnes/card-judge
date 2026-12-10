package websocket

import (
	"bytes"
	"context"
	"errors"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"time"
	"uuid"

	"github.com/coder/websocket"
	"github.com/grantfbarnes/card-judge/auth"
	"github.com/grantfbarnes/card-judge/database"
)

const (
	// Time allowed to write a message to the peer.
	writeWait = 10 * time.Second

	// Time allowed to receive a pong after sending a ping.
	pongWait = 10 * time.Second

	// Send pings to peer with this period.
	pingPeriod = 54 * time.Second

	// Maximum message size allowed from peer.
	maxMessageSize = 2048

	// Maximum chat message length in characters, matches the chat input maxlength.
	maxChatLength = 255
)

var (
	newline = []byte{'\n'}
	space   = []byte{' '}
)

var lobbyHubs = make(map[uuid.UUID]*Hub)

// Client is a middleman between the websocket connection and the hub.
type Client struct {
	user database.User

	hub *Hub

	// The websocket connection.
	conn *websocket.Conn

	// Context for the lifetime of the connection, cancelled when readPump exits.
	ctx    context.Context
	cancel context.CancelFunc

	// Buffered channel of outbound messages.
	send chan []byte
}

// readPump pumps messages from the websocket connection to the hub.
//
// The application runs readPump in a per-connection goroutine. The application
// ensures that there is at most one reader on a connection by executing all
// reads from this goroutine.
func (c *Client) readPump() {
	defer func() {
		c.hub.unregister <- c
		c.cancel()
		c.conn.CloseNow()
	}()
	c.conn.SetReadLimit(maxMessageSize)
	for {
		_, message, err := c.conn.Read(c.ctx)
		if err != nil {
			if isUnexpectedReadError(err) {
				log.Printf("error: %v", err)
			}
			break
		}
		message = bytes.TrimSpace(bytes.ReplaceAll(message, newline, space))
		if runes := []rune(string(message)); len(runes) > maxChatLength {
			message = []byte(string(runes[:maxChatLength]))
		}
		message = []byte("<green>" + html.EscapeString(c.user.Name) + "</>: " + html.EscapeString(string(message)))
		c.hub.broadcast <- message
	}
}

// writePump pumps messages from the hub to the websocket connection.
//
// A goroutine running writePump is started for each connection. The
// application ensures that there is at most one writer to a connection by
// executing all writes from this goroutine.
func (c *Client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer func() {
		ticker.Stop()
		c.conn.CloseNow()
	}()
	for {
		select {
		case message, ok := <-c.send:
			if !ok {
				// The hub closed the channel.
				_ = c.conn.Close(websocket.StatusNormalClosure, "")
				return
			}

			ctx, cancel := context.WithTimeout(c.ctx, writeWait)
			err := c.conn.Write(ctx, websocket.MessageText, message)
			cancel()
			if err != nil {
				return
			}
		case <-ticker.C:
			// Ping blocks until the pong is received (readPump must be reading).
			ctx, cancel := context.WithTimeout(c.ctx, pongWait)
			err := c.conn.Ping(ctx)
			cancel()
			if err != nil {
				return
			}
		case <-c.ctx.Done():
			return
		}
	}
}

// isUnexpectedReadError reports whether a read error is worth logging,
// filtering out normal closes and abrupt client disconnects.
func isUnexpectedReadError(err error) bool {
	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway, websocket.StatusNoStatusRcvd:
		return false
	case -1:
		return !errors.Is(err, io.EOF) &&
			!errors.Is(err, io.ErrUnexpectedEOF) &&
			!errors.Is(err, net.ErrClosed) &&
			!errors.Is(err, context.Canceled)
	default:
		return true
	}
}

// ServeWs handles websocket requests from the peer.
func ServeWs(w http.ResponseWriter, r *http.Request) {
	lobbyIdString := r.PathValue("lobbyId")
	lobbyId, err := uuid.Parse(lobbyIdString)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("Failed to get lobby id from path."))
		return
	}

	userId, err := auth.GetUserId(r)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("Failed to get user id."))
		return
	}

	user, err := database.GetUser(userId)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("Failed to get user."))
		return
	}

	hasLobbyAccess, err := database.UserHasLobbyAccess(userId, lobbyId)
	if err != nil || !hasLobbyAccess {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("User does not have access."))
		return
	}

	if _, ok := lobbyHubs[lobbyId]; !ok {
		newHub := newHub(lobbyId)
		go newHub.run()
		lobbyHubs[lobbyId] = newHub
	}
	hub := lobbyHubs[lobbyId]

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		log.Println(err)
		return
	}

	// Not derived from r.Context(), which is cancelled once this handler returns.
	ctx, cancel := context.WithCancel(context.Background())
	client := &Client{
		hub:    hub,
		conn:   conn,
		ctx:    ctx,
		cancel: cancel,
		send:   make(chan []byte, 256),
		user:   user,
	}
	client.hub.register <- client

	// Allow collection of memory referenced by the caller by doing all work in
	// new goroutines.
	go client.writePump()
	go client.readPump()
}
