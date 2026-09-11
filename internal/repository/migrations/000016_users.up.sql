-- 000016_users.up.sql: 创建轻量用户与权限表
CREATE TABLE IF NOT EXISTS users (
    id            BIGSERIAL PRIMARY KEY,
    username      VARCHAR(64) UNIQUE NOT NULL,
    name          VARCHAR(128) NOT NULL,
    email         VARCHAR(128),
    avatar        TEXT,
    role          VARCHAR(32) NOT NULL DEFAULT 'operator', -- admin / operator / viewer
    auth_source   VARCHAR(32) NOT NULL DEFAULT 'oauth2',   -- oauth2 / local / mock
    oauth_sub     VARCHAR(128),                            -- OAuth2 IdP 唯一主体 ID
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_login_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_users_username ON users(username);
CREATE INDEX IF NOT EXISTS idx_users_oauth_sub ON users(oauth_sub);
