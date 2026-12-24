-- The last push GitHub delivered for each repository, signature verified.
--
-- Enclii reads a manifest when GitHub delivers a push. A repository GitHub never
-- calls Enclii about looks exactly like one that is not being changed, so its
-- declared hostnames went unrecorded with nothing to show for it. This is the
-- evidence onboarding needs to say so. GitHub cannot be asked instead: an
-- organisation webhook does not appear in a repository's own hook list.
--
-- One row per repository, whether or not a service is registered for it, so a
-- repository's first onboarding can already be answered. Names are stored in
-- lower case because GitHub matches them case-insensitively.
CREATE TABLE IF NOT EXISTS github_push_receipts (
    repo_full_name TEXT PRIMARY KEY CHECK (repo_full_name = lower(repo_full_name)),
    last_ref       TEXT NOT NULL,
    last_push_at   TIMESTAMPTZ NOT NULL
);
