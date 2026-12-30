package conversations

import (
	"cmp"
	"slices"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/handlers"
	"github.com/dawnim/laravel-go-server/models"
	"github.com/dawnim/laravel-go-server/services"
)

type Conversation struct {
	PeerID      int64                `json:"peer_id"`
	Name        string               `json:"name"`
	Avatar      string               `json:"avatar"`
	Unread      int                  `db:"-" json:"unread"`
	LastMessage *models.AdminMessage `db:"-" json:"last_message"`
}

func Index(r *web.Request) *web.Response {
	id := models.CurrentUser(r).ID
	peers, err := db.Table("admin_users").Select("id as peer_id", "name", "avatar").WhereEq("status", 1).Where("id", "!=", id).OrderBy("id").Get[Conversation](r)
	if err != nil {
		return web.Fail(err)
	}
	type summary struct {
		PeerID, LastID int64
		Unread         int
	}
	// One aggregate for both directions and unread counts, then one lookup for
	// the latest rows. No private message text is copied to a second table.
	summaries, err := db.Table("admin_messages").SelectRaw("CASE WHEN sender_id = ? THEN receiver_id ELSE sender_id END AS peer_id, MAX(id) AS last_id, SUM(CASE WHEN receiver_id = ? AND read_at = 0 THEN 1 ELSE 0 END) AS unread", id, id).WhereEq("sender_id", id).OrWhereEq("receiver_id", id).GroupBy("peer_id").Get[summary](r)
	if err != nil {
		return web.Fail(err)
	}
	var ids []int64
	counts := map[int64]int{}
	for _, s := range summaries {
		ids = append(ids, s.LastID)
		counts[s.PeerID] = s.Unread
	}
	if len(ids) > 0 {
		latest, err := model.Query[models.AdminMessage]().WhereIn("id", ids).Get(r)
		if err != nil {
			return web.Fail(err)
		}
		if err := services.LoadMessageFiles(r, latest); err != nil {
			return web.Fail(err)
		}
		byID := map[int64]*models.AdminMessage{}
		for i, msg := range latest {
			peer := msg.SenderID
			if peer == id {
				peer = msg.ReceiverID
			}
			byID[peer] = &latest[i]
		}
		for i, p := range peers {
			peers[i].LastMessage = byID[p.PeerID]
			peers[i].Unread = counts[p.PeerID]
		}
		slices.SortStableFunc(peers, func(a, b Conversation) int { return cmp.Compare(lastID(b), lastID(a)) })
	}
	return handlers.OK(map[string]any{"items": peers})
}
func lastID(c Conversation) int64 {
	if c.LastMessage == nil {
		return 0
	}
	return c.LastMessage.ID
}

func Read(r *web.Request) *web.Response {
	peer, err := handlers.ID(r)
	if err != nil {
		return web.Fail(err)
	}
	var in struct {
		ThroughID int64 `json:"through_id"`
	}
	if err := r.BindInto(&in); err != nil {
		return web.Fail(err)
	}
	return handlers.Result(nil, services.ReadMessages(r, models.CurrentUser(r).ID, peer, in.ThroughID))
}
