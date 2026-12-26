package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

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

func Authenticate(r *web.Request) (*models.AdminUser, error) {
	token := r.BearerToken()
	if token == "" {
		return nil, nil
	}
	session, err := model.Query[models.AdminSession]().WhereEq("token_hash", TokenHash(token)).WhereGt("expires_at", date.Now(r).Unix()).First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user, err := model.Query[models.AdminUser]().WhereEq("status", 1).Find(r, session.UserID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	user.SessionID = session.ID
	if err = user.LoadGrants(r); err != nil {
		return nil, err
	}
	return &user, nil
}

func MemberID(userID, sessionID int64) string { return fmt.Sprintf("admin-%d-%d", userID, sessionID) }

func ValidSession(ctx context.Context, channel, member string) bool {
	var userID, id int64
	if _, err := fmt.Sscanf(member, "admin-%d-%d", &userID, &id); err != nil || member != MemberID(userID, id) || channel != fmt.Sprintf("admin.%d", userID) {
		return false
	}
	ok, err := db.Table("admin_sessions").Join("admin_users", "admin_users.id", "=", "admin_sessions.user_id").WhereEq("admin_users.status", 1).WhereEq("admin_sessions.id", id).WhereEq("admin_sessions.user_id", userID).WhereGt("admin_sessions.expires_at", date.Now(ctx).Unix()).Exists(ctx)
	return err == nil && ok
}

func Revoke(ctx context.Context, userID, sessionID int64) error {
	q := model.Query[models.AdminSession]().WhereEq("user_id", userID)
	if sessionID != 0 {
		q = q.WhereEq("id", sessionID)
	}
	sessions, err := q.Get(ctx)
	if err != nil {
		return err
	}
	if _, err = q.Delete(ctx); err != nil {
		return err
	}
	return db.AfterCommit(ctx, func(ctx context.Context) error {
		for _, session := range sessions {
			Disconnect(ctx, MemberID(userID, session.ID))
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
