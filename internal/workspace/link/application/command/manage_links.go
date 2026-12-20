package command

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	linkdomain "umami-go/internal/workspace/link/domain"
	"umami-go/shared/common/idgen"
	"umami-go/shared/infrastructure/cache"
	"umami-go/shared/infrastructure/database"
)

const (
	slugCacheRedisTTL = 30 * time.Second
	slugCacheLocalTTL = 5 * time.Second
	slugCacheMaxLocal = 4096
)

type localSlugEntry struct {
	link      linkdomain.Link
	expiresAt time.Time
}

// ManageLinks 承载短链与追踪像素的增改删、受缓存加速的公开解析与命中落库用例（单事务边界，规范 §4.1）。
type ManageLinks struct {
	tx          database.TransactionManager
	perms       linkdomain.WebsitePermissionReader
	repo        linkdomain.Repository
	cacheStore  cache.Store
	hitRecorder linkdomain.HitRecorder

	localMu    sync.RWMutex
	localCache map[string]localSlugEntry
}

func NewManageLinks(
	tx database.TransactionManager,
	perms linkdomain.WebsitePermissionReader,
	repo linkdomain.Repository,
) *ManageLinks {
	return &ManageLinks{
		tx:         tx,
		perms:      perms,
		repo:       repo,
		localCache: make(map[string]localSlugEntry),
	}
}

// WithCacheStore 挂载共享 Redis 缓存，在多副本下统一加速 /q/:slug 与 /p/:slug 只读解析并在改删提交后即时失效。
func (c *ManageLinks) WithCacheStore(store cache.Store) *ManageLinks {
	c.cacheStore = store
	return c
}

// WithHitRecorder 挂载异步批量命中缓冲，解除公开短链与像素热路径对主库写事务与单行锁的同步依赖。
func (c *ManageLinks) WithHitRecorder(recorder linkdomain.HitRecorder) *ManageLinks {
	c.hitRecorder = recorder
	return c
}

type CreateLinkInput struct {
	ActorID   uuid.UUID
	WebsiteID uuid.UUID
	Kind      string
	Name      string
	Slug      string
	TargetURL string
}

func (c *ManageLinks) HandleCreateLink(ctx context.Context, in CreateLinkInput) (linkdomain.Link, error) {
	kind, err := linkdomain.ValidateKind(in.Kind)
	if err != nil {
		return linkdomain.Link{}, err
	}
	name, err := linkdomain.ValidateName(in.Name)
	if err != nil {
		return linkdomain.Link{}, err
	}
	slug, err := linkdomain.ValidateOrGenerateSlug(in.Slug)
	if err != nil {
		return linkdomain.Link{}, err
	}
	targetURL, err := linkdomain.ValidateTargetURL(kind, in.TargetURL)
	if err != nil {
		return linkdomain.Link{}, err
	}

	now := time.Now().UTC()
	var created linkdomain.Link
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, in.ActorID, in.WebsiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessWrite {
			return linkdomain.ErrWebsiteForbidden
		}
		item, cErr := c.repo.CreateLink(txCtx, linkdomain.Link{
			ID:        idgen.MustNewV7(),
			WebsiteID: in.WebsiteID,
			Kind:      kind,
			Name:      name,
			Slug:      slug,
			TargetURL: targetURL,
			Enabled:   true,
			CreatedBy: in.ActorID,
			CreatedAt: now,
			UpdatedAt: now,
		})
		if cErr != nil {
			return cErr
		}
		created = item
		return nil
	}); err != nil {
		return linkdomain.Link{}, err
	}
	c.invalidateSlugCache(ctx, created.Kind, created.Slug)
	return created, nil
}

type UpdateLinkInput struct {
	ActorID   uuid.UUID
	WebsiteID uuid.UUID
	LinkID    uuid.UUID
	Name      *string
	TargetURL *string
	Enabled   *bool
}

func (c *ManageLinks) HandleUpdateLink(ctx context.Context, in UpdateLinkInput) (linkdomain.Link, error) {
	var updated linkdomain.Link
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, in.ActorID, in.WebsiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessWrite {
			return linkdomain.ErrWebsiteForbidden
		}
		existing, fErr := c.repo.FindLinkByID(txCtx, in.WebsiteID, in.LinkID)
		if fErr != nil {
			return fErr
		}
		name := existing.Name
		if in.Name != nil {
			v, vErr := linkdomain.ValidateName(*in.Name)
			if vErr != nil {
				return vErr
			}
			name = v
		}
		targetURL := existing.TargetURL
		if in.TargetURL != nil {
			v, vErr := linkdomain.ValidateTargetURL(existing.Kind, *in.TargetURL)
			if vErr != nil {
				return vErr
			}
			targetURL = v
		}
		enabled := existing.Enabled
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		item, uErr := c.repo.UpdateLink(txCtx, in.WebsiteID, in.LinkID, name, targetURL, enabled, time.Now().UTC())
		if uErr != nil {
			return uErr
		}
		updated = item
		return nil
	}); err != nil {
		return linkdomain.Link{}, err
	}
	// 事务提交后再失效缓存，避免并发请求将旧值重新读回缓存（通则 §3.5）。
	c.invalidateSlugCache(ctx, updated.Kind, updated.Slug)
	return updated, nil
}

func (c *ManageLinks) HandleDeleteLink(ctx context.Context, actorID, websiteID, linkID uuid.UUID) error {
	var deletedKind, deletedSlug string
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		level, pErr := c.perms.ResolveWebsiteAccess(txCtx, actorID, websiteID)
		if pErr != nil {
			return pErr
		}
		if level < linkdomain.AccessWrite {
			return linkdomain.ErrWebsiteForbidden
		}
		existing, fErr := c.repo.FindLinkByID(txCtx, websiteID, linkID)
		if fErr != nil {
			return fErr
		}
		affected, dErr := c.repo.DeleteLink(txCtx, websiteID, linkID)
		if dErr != nil {
			return dErr
		}
		if affected == 0 {
			return linkdomain.ErrLinkNotFound
		}
		deletedKind = existing.Kind
		deletedSlug = existing.Slug
		return nil
	}); err != nil {
		return err
	}
	c.invalidateSlugCache(ctx, deletedKind, deletedSlug)
	return nil
}

// HandleHitAndResolve 解析启用状态的短链/像素并记录命中留痕。
// 生产装配挂载 HitRecorder 后热路径零写事务：优先命中短缓存或只读事务解析，命中事件非阻塞入队异步批刷；
// 未挂载 HitRecorder 时回落单事务同步记录，兼容直接构造用例的确定性测试。
func (c *ManageLinks) HandleHitAndResolve(
	ctx context.Context,
	slug, kind, rawReferer, userAgent string,
) (linkdomain.Link, error) {
	cleanSlug := strings.TrimSpace(slug)
	if cleanSlug == "" {
		return linkdomain.Link{}, linkdomain.ErrLinkNotFound
	}
	ua := strings.TrimSpace(userAgent)
	if len(ua) > 256 {
		ua = ua[:256]
	}

	if c.hitRecorder != nil {
		found, err := c.resolveActiveLinkCached(ctx, cleanSlug, kind)
		if err != nil {
			return linkdomain.Link{}, err
		}
		hit := linkdomain.LinkHit{
			ID:             idgen.MustNewV7(),
			LinkID:         found.ID,
			WebsiteID:      found.WebsiteID,
			ReferrerDomain: linkdomain.ExtractReferrerDomain(rawReferer),
			UserAgent:      ua,
			CreatedAt:      time.Now().UTC(),
		}
		if !c.hitRecorder.Enqueue(hit) {
			slog.Warn("link hit spool full, dropping hit telemetry without disrupting redirect",
				"link_id", found.ID,
				"kind", found.Kind,
			)
		}
		return found, nil
	}

	var found linkdomain.Link
	if err := database.RunTx(ctx, c.tx, func(txCtx context.Context) error {
		item, fErr := c.repo.FindActiveLinkBySlug(txCtx, cleanSlug, kind)
		if fErr != nil {
			return fErr
		}
		if err := c.repo.IncrementLinkHitCount(txCtx, item.ID); err != nil {
			return err
		}
		if err := c.repo.InsertLinkHit(txCtx, linkdomain.LinkHit{
			ID:             idgen.MustNewV7(),
			LinkID:         item.ID,
			WebsiteID:      item.WebsiteID,
			ReferrerDomain: linkdomain.ExtractReferrerDomain(rawReferer),
			UserAgent:      ua,
			CreatedAt:      time.Now().UTC(),
		}); err != nil {
			return err
		}
		item.HitCount++
		found = item
		return nil
	}); err != nil {
		return linkdomain.Link{}, err
	}
	return found, nil
}

func slugCacheKey(kind, slug string) string {
	return "link:slug:" + kind + ":" + slug
}

func (c *ManageLinks) resolveActiveLinkCached(ctx context.Context, slug, kind string) (linkdomain.Link, error) {
	key := slugCacheKey(kind, slug)
	now := time.Now().UTC()

	// Redis 启用时仅用共享 Redis 作为跨节点一致缓存，避免多副本进程内缓存停用延迟。
	if c.cacheStore != nil && c.cacheStore.Enabled() {
		rCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		cached, hit, err := cache.GetJSON[linkdomain.Link](rCtx, c.cacheStore, key)
		cancel()
		if err == nil && hit {
			return cached, nil
		}
	} else {
		c.localMu.RLock()
		entry, hit := c.localCache[key]
		c.localMu.RUnlock()
		if hit && now.Before(entry.expiresAt) {
			return entry.link, nil
		}
	}

	var found linkdomain.Link
	if err := database.RunReadTx(ctx, c.tx, func(txCtx context.Context) error {
		var fErr error
		found, fErr = c.repo.FindActiveLinkBySlug(txCtx, slug, kind)
		return fErr
	}); err != nil {
		return linkdomain.Link{}, err
	}

	if c.cacheStore != nil && c.cacheStore.Enabled() {
		wCtx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = cache.SetJSON(wCtx, c.cacheStore, key, found, slugCacheRedisTTL)
		cancel()
	} else {
		c.localMu.Lock()
		if len(c.localCache) >= slugCacheMaxLocal {
			for k, v := range c.localCache {
				if !now.Before(v.expiresAt) {
					delete(c.localCache, k)
				}
			}
			if len(c.localCache) >= slugCacheMaxLocal {
				c.localCache = make(map[string]localSlugEntry)
			}
		}
		c.localCache[key] = localSlugEntry{
			link:      found,
			expiresAt: now.Add(slugCacheLocalTTL),
		}
		c.localMu.Unlock()
	}
	return found, nil
}

func (c *ManageLinks) invalidateSlugCache(ctx context.Context, kind, slug string) {
	if kind == "" || slug == "" {
		return
	}
	key := slugCacheKey(kind, slug)
	c.localMu.Lock()
	delete(c.localCache, key)
	c.localMu.Unlock()
	if c.cacheStore != nil && c.cacheStore.Enabled() {
		dCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		_ = c.cacheStore.Delete(dCtx, key)
		cancel()
	}
}
