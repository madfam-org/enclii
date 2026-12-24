# Local recovery drill

Use this offline preflight to check that the CLI can restore its own synthetic
file from a specific gzip archive and detect substitution or corruption. Run as
an ordinary user with a trusted local temporary directory.

```sh
enclii ops storage local-drill --json
```

Omit `--json` for a human-readable result. No login is required. The command
skips stored credential loading and renewal. It rejects profile, API endpoint,
token and apply flags, custom paths and positional arguments. There is no
connection to an operator API, database, backup store or cluster.

## What a pass covers

1. The CLI creates a private temporary directory, writes a random marker and
   two synthetic rows, and verifies their SHA-256 after reopening the source.
2. It writes a gzip backup, pins the archive SHA-256 in memory, removes the
   source file and verifies its absence.
3. It rejects a truncated copy and a different valid gzip archive against the
   pinned digest.
4. It creates a fresh destination, reads back the saved backup, verifies its
   digest and decompresses at most 1 KiB of records plus one overflow byte.
   It reopens the restored file and checks the hash of the entire original
   fixture, including both rows and the marker.
5. It removes the known files and directories and checks that the workspace
   is absent. Unexpected files block cleanup and fail the run.

## Interpret the receipt

Require exit code zero and a complete JSON receipt with `scope` equal to
`local-synthetic`, `live_restore_verified` equal to `false`, and all five
of `passed`, `truncation_rejected`, `substitution_rejected`,
`integrity_verified` and `cleanup_verified` equal to `true`.

The evidence includes UTC `started_at`, `backup_sha256`, total `elapsed_us`
including cleanup, and `restore_and_verify_us` for the fresh restore and final
integrity check. Each run uses a new random marker, so backup digests vary.
The receipt contains no fixture contents or temporary paths.

Treat a nonzero exit, missing receipt or incomplete evidence as a failed
preflight. A drill failure reports `failed_at` when possible. After interruption
or unverified cleanup, stop automated retries. Inspect the local temporary
directory for an `enclii-local-drill-` directory owned by the interrupted run.
Confirm ownership and contents before removing residue. Never delete by prefix.

The timing describes a tiny local file. This drill provides no evidence of
database recovery, Longhorn restore capability, available placement capacity,
production recovery time or production data integrity. Keep storage changes
gated on separately authorized volume-specific restore and placement evidence.

## Boundary checkpoint

On 2026-12-13 the Enclii CLI maintainers own this public synthetic recovery
procedure. Site-specific recovery plans, infrastructure details and operational
evidence belong in private `internal-devops` records under the
[public repository boundary](../PUBLIC_REPO_BOUNDARY.md).
