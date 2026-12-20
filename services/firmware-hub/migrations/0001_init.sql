CREATE TABLE builds (
    id          BIGSERIAL PRIMARY KEY,
    source      TEXT        NOT NULL,              -- release tag it came from, or 'upload'
    branch      TEXT        NOT NULL,
    commit_sha  TEXT        NOT NULL,
    sha256      TEXT        NOT NULL,
    manifest    JSONB       NOT NULL,              -- full manifest.json from toolchain/build.sh
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (commit_sha, sha256)
);

CREATE UNIQUE INDEX builds_source_uniq ON builds (source) WHERE source <> 'upload';
CREATE INDEX builds_branch_id ON builds (branch, id DESC);

CREATE TABLE firmware_blobs (
    build_id BIGINT PRIMARY KEY REFERENCES builds (id) ON DELETE CASCADE,
    data     BYTEA  NOT NULL
);
