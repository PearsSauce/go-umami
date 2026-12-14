-- +goose Up
-- workspace.link 独占建表：短链（/q/:slug）与追踪像素（/p/:slug）配置及命中留痕。
CREATE TABLE IF NOT EXISTS workspace_links (
    id          UUID PRIMARY KEY,
    website_id  UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN ('link', 'pixel')),
    name        TEXT NOT NULL,
    slug        TEXT NOT NULL UNIQUE,
    target_url  TEXT NOT NULL DEFAULT '',
    enabled     BOOLEAN NOT NULL DEFAULT TRUE,
    hit_count   BIGINT NOT NULL DEFAULT 0 CHECK (hit_count >= 0),
    created_by  UUID NOT NULL REFERENCES iam_users(id) ON DELETE RESTRICT,
    created_at  TIMESTAMPTZ NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workspace_links_site_kind
    ON workspace_links (website_id, kind, created_at DESC);

CREATE TABLE IF NOT EXISTS workspace_link_hits (
    id              UUID PRIMARY KEY,
    link_id         UUID NOT NULL REFERENCES workspace_links(id) ON DELETE CASCADE,
    website_id      UUID NOT NULL REFERENCES workspace_websites(id) ON DELETE CASCADE,
    referrer_domain TEXT NOT NULL DEFAULT '',
    user_agent      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workspace_link_hits_link_time
    ON workspace_link_hits (website_id, link_id, created_at DESC);

-- +goose Down
DROP TABLE IF EXISTS workspace_link_hits;
DROP TABLE IF EXISTS workspace_links;
