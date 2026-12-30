package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/schedule"
	"go.laravel.com/web"

	"github.com/dawnim/laravel-go-server/models"
)

func TokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func StartSession(ctx context.Context, id int64, remember bool) (string, error) {
	token := rand.Text() + rand.Text()
	ttl := 12 * time.Hour
	if remember {
		ttl = 30 * 24 * time.Hour
	}
	now := date.Now(ctx)
	session := models.AdminSession{UserID: id, TokenHash: TokenHash(token), CreatedAt: now.Unix(), ExpiresAt: now.Add(ttl).Unix()}
	return token, model.Create(ctx, &session)
}

// HTTP requests and WebSocket subscriptions share the same session policy.
func activeSessions(ctx context.Context) *db.Query {
	return db.Table("admin_sessions as s").Join("admin_users as u", "u.id", "=", "s.user_id").
		WhereGt("s.expires_at", date.Now(ctx).Unix()).WhereEq("u.status", 1)
}

func Authenticate(r *web.Request) (*models.AdminUser, error) {
	token := r.BearerToken()
	if token == "" {
		return nil, nil
	}
	session, err := activeSessions(r).WhereEq("s.token_hash", TokenHash(token)).
		Select("u.*", "s.id as login_id").First[struct {
		models.AdminUser
		LoginID int64
	}](r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	session.SessionID = session.LoginID
	session.FieldReads = laravel.ServicesOf[*Navigation](r).FieldReads
	if err := session.LoadGrants(r); err != nil {
		return nil, err
	}
	return &session.AdminUser, nil
}

func MemberID(userID, sessionID int64) string { return fmt.Sprintf("admin-%d-%d", userID, sessionID) }

func ValidSession(ctx context.Context, channel, member string) bool {
	var userID, id int64
	if _, err := fmt.Sscanf(member, "admin-%d-%d", &userID, &id); err != nil || member != MemberID(userID, id) || channel != fmt.Sprintf("admin.%d", userID) {
		return false
	}
	ok, err := activeSessions(ctx).WhereEq("s.id", id).WhereEq("s.user_id", userID).Exists(ctx)
	return err == nil && ok
}

func Revoke(ctx context.Context, userID, sessionID int64) error {
	q := model.Query[models.AdminSession]().WhereEq("user_id", userID)
	if sessionID != 0 {
		q = q.WhereEq("id", sessionID)
	}
	ids, err := q.Select().Pluck[int64](ctx, "id")
	if err != nil {
		return err
	}
	if _, err = q.Delete(ctx); err != nil {
		return err
	}
	return db.AfterCommit(ctx, func(ctx context.Context) error {
		for _, id := range ids {
			Disconnect(ctx, MemberID(userID, id))
		}
		return nil
	})
}

func ScheduleSessions(_ context.Context, s *schedule.Schedule) {
	s.Call("admin:prune-sessions", func(ctx context.Context) error {
		_, err := model.Query[models.AdminSession]().Where("expires_at", "<=", date.Now(ctx).Unix()).Delete(ctx)
		return err
	}).Hourly().OnOneRunner()
}
