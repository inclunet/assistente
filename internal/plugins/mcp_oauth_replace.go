package plugins

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/oauthflow"
	"assistente/internal/portability"
	"assistente/internal/userctx"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrMCPLoginCanceled = errors.New("PLUGIN_MCP_LOGIN_CANCELED")

// ReplaceMCPOAuth authenticates outside both the inventory writer and vault lock.
func (i *Inventory) ReplaceMCPOAuth(ctx context.Context, id, digest, key, review, request string, admit commandsecurity.Admission) (result error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	serverID, _, _ := strings.Cut(request, ":")
	bookingKey := [2]string{owner, serverID}
	value, ok := i.oauthBookings.Load(bookingKey)
	if !ok {
		return ErrMCPLoginCanceled
	}
	booking := value.(*mcpLoginBooking)
	sessionID, _ := userctx.SessionIDFromContext(ctx)
	if booking.sessionID != sessionID || booking.review != review || booking.request != request || !booking.started.CompareAndSwap(false, true) {
		return ErrMCPReviewChanged
	}
	defer i.releaseMCPBooking(bookingKey, booking)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	unwatch := context.AfterFunc(booking.ctx, cancel)
	defer unwatch()
	defer func() {
		if result != nil && booking.ctx.Err() != nil && !errors.Is(result, ErrMCPSyncPending) {
			result = errors.Join(ErrMCPLoginCanceled, result)
		}
	}()
	if booking.ctx.Err() != nil {
		return errors.Join(ErrMCPLoginCanceled, context.Canceled)
	}
	if review == "" || i.vault == nil || i.authorizeReplacement == nil || i.toolConsumers == nil || i.indexToolConsumers == nil || i.syncAccountMCP == nil {
		return ErrMCPReviewChanged
	}
	if err := admit.Check(); err != nil {
		return err
	}
	snap, err := i.installedSnapshot(ctx, id, digest)
	if err != nil {
		return err
	}
	cfg, err := installedMCPConfig(snap, key)
	if err != nil {
		return err
	}
	endpoints := map[string]mcp.ServerConfig{cfg.Name: cfg}
	oauth, err := i.oauthCandidates(ctx, owner, endpoints)
	if err != nil {
		return err
	}
	check := func(db *gorm.DB) (database.MCPServer, error) {
		var row database.MCPServer
		var count int64
		if err := db.WithContext(ctx).Model(&database.PluginInstallation{}).Where("id=? AND user_id=? AND digest=? AND disabled=?", id, owner, digest, false).Count(&count).Error; err != nil {
			return row, err
		}
		if count != 1 {
			return row, ErrMCPReviewChanged
		}
		matches, bound, err := mcpCandidates(ctx, db, owner, []string{cfg.Name}, endpoints, nil, id, digest)
		if err != nil {
			return row, err
		}
		if bound[key] || len(matches[cfg.Name]) != 1 {
			return row, ErrMCPReviewChanged
		}
		for _, candidate := range matches[cfg.Name] {
			row = candidate
		}
		token, err := reviewedOAuthChange(ctx, db, row, cfg, id, digest, key, oauth)
		if err != nil {
			return row, err
		}
		if token != review {
			return row, ErrMCPReviewChanged
		}
		return row, nil
	}
	row, err := check(i.db)
	if err != nil {
		return err
	}
	if row.ID != serverID {
		return ErrMCPReviewChanged
	}
	components, err := i.InstalledComponents(ctx, id, digest)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(components, func(c Component) bool { return c.Key == key && c.MCPOAuthReview == review }) {
		return ErrMCPReviewChanged
	}
	store, err := i.vault.OAuthStore(ctx)
	if err != nil {
		return err
	}
	replacer, ok := store.(interface {
		ReplaceWithAdmittedConsumer(context.Context, oauthflow.Record, oauthflow.Record, func(*gorm.DB) error, func(*gorm.DB, func() error) error) error
	})
	if !ok {
		return ErrComponentUnavailable
	}
	old, err := store.Load(ctx, row.OAuthAuthorizationID)
	if err != nil {
		return err
	}
	if old.ConsumerID != row.ID || old.Resource != row.URL || old.UserID != owner || old.Integration != "mcp" {
		return ErrMCPReviewChanged
	}
	grantID, err := uuid.NewV7()
	if err != nil {
		return err
	}
	cfg.ID, cfg.UserID, cfg.Slug, cfg.OAuthAuthorizationID = row.ID, owner, row.Slug, grantID.String()
	target := row
	target.URL, target.OAuthAuthorizationID = cfg.URL, cfg.OAuthAuthorizationID
	pending, err := portability.PendingMCPOAuth(target, publicOAuthConfig(cfg))
	if err != nil {
		return err
	}
	next, err := i.authorizeReplacement(ctx, cfg, pending)
	if errors.Is(ctx.Err(), context.Canceled) {
		return errors.Join(ErrMCPLoginCanceled, ctx.Err())
	}
	if err != nil {
		return err
	}
	if next.ID != pending.ID || next.Resource != cfg.URL || next.ConsumerID != row.ID {
		return ErrMCPReviewChanged
	}
	err = i.toolConsumers(i.indexToolConsumers, func(refs map[string][]string, complete bool) error {
		if !complete {
			return ErrMCPReviewChanged
		}
		return replacer.ReplaceWithAdmittedConsumer(ctx, old, next, func(tx *gorm.DB) error {
			current, err := check(tx)
			if err != nil {
				return err
			}
			if err := i.checkMCPReplacementConsumers(ctx, tx, owner, current, refs); err != nil {
				return err
			}
			if err := credentials.CheckLegacyOAuthMutation(ctx, tx, owner, row.Slug); err != nil {
				return err
			}
			if err := tx.Model(&current).Updates(map[string]any{"url": cfg.URL, "oauth_authorization_id": next.ID}).Error; err != nil {
				return err
			}
			current.URL, current.OAuthAuthorizationID = cfg.URL, next.ID
			native, err := mcp.ConfigFromServerRecord(current)
			if err != nil {
				return err
			}
			sum, err := mcpConfigDigest(&native)
			if err != nil {
				return err
			}
			return tx.Create(&database.PluginMCPBinding{InstallationID: id, ComponentKey: key, Digest: digest, ServerID: row.ID, Slug: row.Slug, ConfigDigest: sum, ConsumerOnly: true}).Error
		}, func(tx *gorm.DB, commit func() error) error {
			return admit(tx, func() error {
				booking.commitMu.Lock()
				defer booking.commitMu.Unlock()
				if err := booking.ctx.Err(); err != nil {
					return errors.Join(ErrMCPLoginCanceled, err)
				}
				return commit()
			})
		})
	})
	if errors.Is(err, ErrInstallationChanged) || errors.Is(err, oauthflow.ErrConflict) {
		return errors.Join(ErrMCPReviewChanged, err)
	}
	if err != nil {
		return err
	}
	if err := admit.Check(); err != nil {
		return errors.Join(ErrMCPSyncPending, err)
	}
	if err := i.syncAccountMCP(ctx, row.ID); err != nil {
		return errors.Join(ErrMCPSyncPending, err)
	}
	return nil
}

// A booking exists before its cancel button is enabled, even if the renderer
// exits between the two IPC calls. A lost renderer cannot retain it indefinitely.
type mcpLoginBooking struct {
	sessionID string
	request   string
	review    string
	ctx       context.Context
	cancel    context.CancelFunc
	started   atomic.Bool
	commitMu  sync.Mutex
}

func (i *Inventory) PrepareMCPOAuth(ctx context.Context, slug, review string) (string, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return "", err
	}
	if len(review) != 64 {
		return "", ErrMCPReviewChanged
	}
	server, err := mcp.NewDBRepository(i.db).GetServer(ctx, slug)
	if err != nil {
		return "", err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	key := [2]string{owner, server.ID}
	if i.vault == nil {
		return "", ErrComponentUnavailable
	}
	store, err := i.vault.OAuthStore(ctx)
	if err != nil {
		return "", err
	}
	session, ok := store.(interface {
		SessionContext(context.Context) (context.Context, context.CancelFunc)
	})
	if !ok {
		return "", ErrComponentUnavailable
	}
	bound, unbind := session.SessionContext(context.WithoutCancel(ctx))
	lifetime, expire := context.WithTimeout(bound, 10*time.Minute)
	cancel := func() { expire(); unbind() }
	sessionID, _ := userctx.SessionIDFromContext(ctx)
	booking := &mcpLoginBooking{request: server.ID + ":" + id.String(), review: review, ctx: lifetime, cancel: cancel, sessionID: sessionID}
	if _, busy := i.oauthBookings.LoadOrStore(key, booking); busy {
		cancel()
		return "", oauthflow.ErrConflict
	}
	context.AfterFunc(lifetime, func() { cancel(); i.oauthBookings.CompareAndDelete(key, booking) })
	return booking.request, nil
}

func (i *Inventory) releaseMCPBooking(key [2]string, booking *mcpLoginBooking) {
	booking.commitMu.Lock()
	booking.cancel()
	booking.commitMu.Unlock()
	i.oauthBookings.CompareAndDelete(key, booking)
}

func (i *Inventory) CancelMCPOAuth(ctx context.Context, request string) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	serverID, _, _ := strings.Cut(request, ":")
	key := [2]string{owner, serverID}
	if v, ok := i.oauthBookings.Load(key); ok {
		booking := v.(*mcpLoginBooking)
		sessionID, _ := userctx.SessionIDFromContext(ctx)
		if booking.request == request && booking.sessionID == sessionID {
			i.releaseMCPBooking(key, booking)
		}
	}
	return nil
}
