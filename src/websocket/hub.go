package websocket

import (
	"html"
	"sync"
	"uuid"

	"github.com/grantfbarnes/card-judge/database"
)

var (
	// lobbyHubs maps lobby IDs to their active hub.
	lobbyHubs = make(map[uuid.UUID]*Hub)

	// lobbyHubsMu guards lobbyHubs. When both locks are needed, always
	// acquire lobbyHubsMu before Hub.mu to avoid deadlocks.
	lobbyHubsMu sync.Mutex
)

// Hub maintains the set of active clients and broadcasts messages to the
// clients.
type Hub struct {
	// Lobby ID
	lobbyId uuid.UUID

	// mu guards clients and every send to or close of a client's send channel.
	mu sync.Mutex

	// Registered clients.
	clients map[*Client]bool
}

func newHub(lobbyId uuid.UUID) *Hub {
	return &Hub{
		lobbyId: lobbyId,
		clients: make(map[*Client]bool),
	}
}

// registerClient adds the client to the hub for the lobby, creating the hub
// if it does not exist yet.
func registerClient(lobbyId uuid.UUID, client *Client) {
	lobbyHubsMu.Lock()
	defer lobbyHubsMu.Unlock()

	hub, ok := lobbyHubs[lobbyId]
	if !ok {
		hub = newHub(lobbyId)
		lobbyHubs[lobbyId] = hub
	}
	client.hub = hub

	hub.mu.Lock()
	defer hub.mu.Unlock()

	if !hub.userInLobby(client.user.Id) {
		hub.broadcastMessage([]byte("<blue>Player Joined</>: <green>" + html.EscapeString(client.user.Name) + "</>"))
		hub.broadcastMessage([]byte("refresh"))
	}
	hub.clients[client] = true
	hub.sendToClient(client, []byte("<blue>Welcome</>, <green>"+html.EscapeString(client.user.Name)+"</>! You have joined the lobby."))
}

// unregisterClient removes the client from the hub, removing the hub and
// deleting the lobby once the last client leaves.
func (h *Hub) unregisterClient(client *Client) {
	// lobbyHubsMu is held so a new client cannot register to this hub
	// between it becoming empty and it being removed from lobbyHubs.
	lobbyHubsMu.Lock()
	defer lobbyHubsMu.Unlock()

	h.mu.Lock()
	defer h.mu.Unlock()

	h.removeClient(client)
	if !h.userInLobby(client.user.Id) {
		_ = database.SetPlayerInactive(h.lobbyId, client.user.Id)
		h.broadcastMessage([]byte("<red>Player Left</>: <green>" + html.EscapeString(client.user.Name) + "</>"))
		h.broadcastMessage([]byte("refresh"))
	}

	if len(h.clients) == 0 && lobbyHubs[h.lobbyId] == h {
		delete(lobbyHubs, h.lobbyId)
		_ = database.DeleteLobby(h.lobbyId)
	}
}

// removeClient deletes the client and closes its send channel, if it is
// still registered. Caller must hold h.mu.
func (h *Hub) removeClient(client *Client) {
	if _, ok := h.clients[client]; ok {
		delete(h.clients, client)
		close(client.send)
	}
}

// userInLobby reports whether any client for the user is registered.
// Caller must hold h.mu.
func (h *Hub) userInLobby(userId uuid.UUID) bool {
	for c := range h.clients {
		if c.user.Id == userId {
			return true
		}
	}
	return false
}

// sendToClient queues the message without blocking, dropping the client if
// its buffer is full. Caller must hold h.mu.
func (h *Hub) sendToClient(client *Client, message []byte) {
	select {
	case client.send <- message:
	default:
		h.removeClient(client)
	}
}

// broadcastMessage queues the message for every client. Caller must hold h.mu.
func (h *Hub) broadcastMessage(message []byte) {
	for client := range h.clients {
		h.sendToClient(client, message)
	}
}

// getHub returns the active hub for the lobby, if any.
func getHub(lobbyId uuid.UUID) (*Hub, bool) {
	lobbyHubsMu.Lock()
	defer lobbyHubsMu.Unlock()
	hub, ok := lobbyHubs[lobbyId]
	return hub, ok
}

func LobbyBroadcast(lobbyId uuid.UUID, message string) {
	hub, ok := getHub(lobbyId)
	if !ok {
		return
	}

	hub.mu.Lock()
	defer hub.mu.Unlock()
	hub.broadcastMessage([]byte(message))
}

func PlayerBroadcast(playerId uuid.UUID, message string) {
	player, err := database.GetPlayer(playerId)
	if err != nil {
		return
	}

	hub, ok := getHub(player.LobbyId)
	if !ok {
		return
	}

	hub.mu.Lock()
	defer hub.mu.Unlock()
	for client := range hub.clients {
		if client.user.Id == player.UserId {
			hub.sendToClient(client, []byte(message))
		}
	}
}
