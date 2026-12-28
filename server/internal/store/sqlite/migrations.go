package sqlite

var appendOnlyMigrations = []string{
	`
CREATE TABLE admins (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	username       TEXT    NOT NULL UNIQUE COLLATE NOCASE,
	password_hash  TEXT    NOT NULL,
	totp_secret_enc BLOB   NOT NULL,
	last_totp_step INTEGER NOT NULL DEFAULT 0,
	created_at     INTEGER NOT NULL
);

CREATE TABLE sessions (
	id         TEXT    PRIMARY KEY,
	admin_id   INTEGER NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
	token_hash TEXT    NOT NULL UNIQUE,
	ip         TEXT    NOT NULL DEFAULT '',
	user_agent TEXT    NOT NULL DEFAULT '',
	expires_at INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX idx_sessions_admin ON sessions(admin_id);
CREATE INDEX idx_sessions_expires ON sessions(expires_at);

CREATE TABLE api_tokens (
	id           TEXT    PRIMARY KEY,
	name         TEXT    NOT NULL,
	token_hash   TEXT    NOT NULL UNIQUE,
	scopes_json  TEXT    NOT NULL,
	expires_at   INTEGER,
	last_used_at INTEGER,
	revoked_at   INTEGER,
	created_at   INTEGER NOT NULL
);

-- device_code holds the SHA-256 of the code the CLI keeps, never the code itself.
CREATE TABLE cli_device_codes (
	device_code           TEXT    PRIMARY KEY,
	user_code             TEXT    NOT NULL UNIQUE,
	device_name           TEXT    NOT NULL DEFAULT '',
	requested_scopes_json TEXT    NOT NULL,
	status                TEXT    NOT NULL DEFAULT 'pending'
	                      CHECK (status IN ('pending','approved','denied','consumed')),
	approved_token_id     TEXT    REFERENCES api_tokens(id) ON DELETE SET NULL,
	plaintext_token_enc   BLOB,
	expires_at            INTEGER NOT NULL,
	created_at            INTEGER NOT NULL
);
CREATE INDEX idx_device_codes_expires ON cli_device_codes(expires_at);

CREATE TABLE settings (
	key        TEXT    PRIMARY KEY,
	value      TEXT    NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE pvf_versions (
	id           TEXT    PRIMARY KEY,
	filename     TEXT    NOT NULL,
	sha256       TEXT    NOT NULL,
	size_bytes   INTEGER NOT NULL,
	note         TEXT    NOT NULL DEFAULT '',
	storage_path TEXT    NOT NULL,
	is_active    INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL
);
CREATE INDEX idx_pvf_versions_sha ON pvf_versions(sha256);
CREATE UNIQUE INDEX idx_pvf_versions_active ON pvf_versions(is_active) WHERE is_active = 1;

CREATE TABLE pvf_items (
	id           INTEGER PRIMARY KEY,
	item_id      INTEGER NOT NULL,
	name         TEXT    NOT NULL,
	norm_name    TEXT    NOT NULL,
	category     TEXT    NOT NULL,
	sub_category TEXT    NOT NULL DEFAULT '',
	rarity       INTEGER NOT NULL DEFAULT 0,
	level        INTEGER NOT NULL DEFAULT 0,
	pvf_path     TEXT    NOT NULL DEFAULT '',
	UNIQUE (category, item_id)
);
CREATE INDEX idx_pvf_items_item_id ON pvf_items(item_id);

-- The trigram tokenizer gives substring matches for Chinese names (3+ characters
-- via MATCH, shorter ones via LIKE). Triggers keep the index in sync with pvf_items.
CREATE VIRTUAL TABLE pvf_items_fts USING fts5(
	item_id UNINDEXED, name, norm_name, category UNINDEXED, sub_category UNINDEXED,
	rarity UNINDEXED, level UNINDEXED, pvf_path UNINDEXED,
	content='pvf_items', content_rowid='id', tokenize='trigram'
);
CREATE TRIGGER pvf_items_ai AFTER INSERT ON pvf_items BEGIN
	INSERT INTO pvf_items_fts(rowid, item_id, name, norm_name, category, sub_category, rarity, level, pvf_path)
	VALUES (new.id, new.item_id, new.name, new.norm_name, new.category, new.sub_category, new.rarity, new.level, new.pvf_path);
END;
CREATE TRIGGER pvf_items_ad AFTER DELETE ON pvf_items BEGIN
	INSERT INTO pvf_items_fts(pvf_items_fts, rowid, item_id, name, norm_name, category, sub_category, rarity, level, pvf_path)
	VALUES ('delete', old.id, old.item_id, old.name, old.norm_name, old.category, old.sub_category, old.rarity, old.level, old.pvf_path);
END;
CREATE TRIGGER pvf_items_au AFTER UPDATE ON pvf_items BEGIN
	INSERT INTO pvf_items_fts(pvf_items_fts, rowid, item_id, name, norm_name, category, sub_category, rarity, level, pvf_path)
	VALUES ('delete', old.id, old.item_id, old.name, old.norm_name, old.category, old.sub_category, old.rarity, old.level, old.pvf_path);
	INSERT INTO pvf_items_fts(rowid, item_id, name, norm_name, category, sub_category, rarity, level, pvf_path)
	VALUES (new.id, new.item_id, new.name, new.norm_name, new.category, new.sub_category, new.rarity, new.level, new.pvf_path);
END;

CREATE TABLE bot_registry (
	uid          INTEGER NOT NULL,
	charac_no    INTEGER NOT NULL,
	account_name TEXT    NOT NULL DEFAULT '',
	charac_name  TEXT    NOT NULL DEFAULT '',
	group_name   TEXT    NOT NULL DEFAULT '',
	outfit_json  TEXT    NOT NULL DEFAULT '{}',
	enabled      INTEGER NOT NULL DEFAULT 1,
	created_at   INTEGER NOT NULL,
	PRIMARY KEY (uid, charac_no)
);
CREATE INDEX idx_bot_registry_charac ON bot_registry(charac_no);

-- imported marks rows loaded through the audit import endpoint, so that they
-- can never be mistaken for records written by this server.
CREATE TABLE audit_logs (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	created_at  INTEGER NOT NULL,
	actor_type  TEXT    NOT NULL,
	actor_name  TEXT    NOT NULL,
	module      TEXT    NOT NULL,
	action      TEXT    NOT NULL,
	target      TEXT    NOT NULL DEFAULT '',
	params_json TEXT    NOT NULL DEFAULT '{}',
	status      TEXT    NOT NULL,
	error_msg   TEXT    NOT NULL DEFAULT '',
	imported    INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_audit_created ON audit_logs(created_at);
CREATE INDEX idx_audit_module ON audit_logs(module, action);
`,
	`
CREATE TABLE cdk_batches (
	id                   INTEGER PRIMARY KEY AUTOINCREMENT,
	name                 TEXT    NOT NULL,
	description          TEXT    NOT NULL DEFAULT '',
	code_mode            TEXT    NOT NULL CHECK (code_mode IN ('single_use','shared')),
	prefix               TEXT    NOT NULL DEFAULT '',
	reward_json          TEXT    NOT NULL,
	max_uses_per_account INTEGER NOT NULL DEFAULT 1,
	total_uses_limit     INTEGER NOT NULL DEFAULT 0,
	enabled              INTEGER NOT NULL DEFAULT 1,
	expires_at           INTEGER,
	created_at           INTEGER NOT NULL,
	updated_at           INTEGER NOT NULL
);

-- Codes are stored in upper case. max_uses = 0 means unlimited.
CREATE TABLE cdk_codes (
	code       TEXT    PRIMARY KEY,
	batch_id   INTEGER NOT NULL REFERENCES cdk_batches(id) ON DELETE CASCADE,
	status     TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active','used','revoked')),
	max_uses   INTEGER NOT NULL DEFAULT 1,
	used_count INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);
CREATE INDEX idx_cdk_codes_batch ON cdk_codes(batch_id, status);

-- The history outlives its batch, so batch_id is no foreign key and the name
-- and reward are copied. A row that stays 'pending' was cut off by a crash or
-- delivered only in part: it keeps the code used until somebody has checked it.
CREATE TABLE cdk_redemptions (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	batch_id     INTEGER NOT NULL,
	batch_name   TEXT    NOT NULL,
	code         TEXT    NOT NULL,
	uid          INTEGER NOT NULL,
	username     TEXT    NOT NULL DEFAULT '',
	charac_no    INTEGER NOT NULL DEFAULT 0,
	charac_name  TEXT    NOT NULL DEFAULT '',
	ip           TEXT    NOT NULL DEFAULT '',
	reward_json  TEXT    NOT NULL,
	status       TEXT    NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','success','failed')),
	error_msg    TEXT    NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL,
	completed_at INTEGER
);
CREATE INDEX idx_cdk_redemptions_account ON cdk_redemptions(batch_id, uid, status);
CREATE INDEX idx_cdk_redemptions_code ON cdk_redemptions(code);
CREATE INDEX idx_cdk_redemptions_uid ON cdk_redemptions(uid);
`,
}
