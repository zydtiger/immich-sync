---
name: immich-sync
description: Migrate or synchronize a macOS Apple Photos library to Immich while preserving edits, Live Photos, RAW+JPEG stacks, XMP metadata, Hidden and Favorite flags, and clean album names.
---

# Apple Photos Export and Immich Upload

Use `immich-sync` to migrate or re-sync a macOS Apple Photos library
(`~/Pictures/Photos Library.photoslibrary`) to Immich while preserving edits,
Live Photos, stacked `RAW+JPEG` pairs, XMP metadata, `Hidden` visibility,
`Favorites`, and clean unprefixed albums.

Never run `immich upload` directly against `originals/` inside
`Photos Library.photoslibrary`: it uploads `Recently Deleted` and `Hidden`
files into the main timeline, drops `Photos.sqlite` edits/captions/dates/albums,
and silently skips cloud-only assets.

## Prerequisites and permissions

- Grant **Full Disk Access** to the terminal or runner so `osxphotos` can read
  `Photos Library.photoslibrary/database/Photos.sqlite`.
- PhotoKit downloads require an active macOS user session and Photos permission.
  If macOS denies access, stop and report the permission requirement.
- Ensure `osxphotos` (either on `PATH` or via `uvx`) and `@immich/cli`
  (`immich` on `PATH`) are available.
- Immich auth is read from `~/.config/immich/auth.yml` (`url` and `key`, with
  HTTP proxy env vars bypassed automatically for direct Immich REST calls).
  Pass `--offline` if `osxphotos` is already cached in `uvx` and a local TLS
  proxy intercepts PyPI.

## Commands

All subcommands accept `--library PATH`, `--auth PATH`, `--pictures-dir DIR`,
`--offline`, and `--json`.

### 1. Read-only preflight

Inspect Immich connectivity, APFS volume free space, missing cloud originals
(`personal`, `shared`, `syndicated_unsaved`), edited assets lacking rendered
derivatives (`path_edited == null`), overlapping `Shared Albums`, and counts of
`Hidden`, `Favorites`, and `RAW+JPEG` pairs:

```sh
immich-sync preflight [--library PATH] [--auth PATH] [--pictures-dir DIR] [--offline] [--json]
```

### 2. Full end-to-end sync

Runs `preflight` -> PhotoKit `download` (if missing personal/shared assets
exist) -> same-volume APFS hardlink `export` -> `immich upload` (`hidden` ->
`timeline` -> `albums`) -> `post-sync` -> `immich server-info` verification ->
staging cleanup on zero upload failures:

```sh
immich-sync run [--library PATH] [--auth PATH] [--pictures-dir DIR] \
  [--offline] [--skip-download] [--skip-post-sync] [--keep-staging] \
  [--dry-run] [--json]
```

### 3. Individual stages

When troubleshooting or running a partial step:

```sh
# Download missing cloud originals via PhotoKit only (caches into Photos library)
immich-sync download [--library PATH] [--pictures-dir DIR] [--offline] [--json]

# Stage hardlinks only under an APFS directory on the same volume as the Photos library
immich-sync export --out "$HOME/Pictures/.immich-export.manual" \
  [--library PATH] [--pictures-dir DIR] [--offline] [--json]

# Reconcile server-side Hidden/Favorite flags and RAW+JPEG stacks (idempotent)
immich-sync post-sync [--library PATH] [--auth PATH] [--pictures-dir DIR] \
  [--offline] [--no-flags] [--no-stack] [--dry-run] [--json]
```

## Enforced invariants

- **Same-volume APFS hardlinks**: refuses to stage across volumes (`st_dev`
  check) and never passes `--exiftool`, `--touch-file`, or `--sidecar-drop-ext`
  with `--export-as-hardlink` (keeping `${filepath}.xmp` sidecars intact).
- **PhotoKit downloads**: always passes `--use-photokit` with
  `--download-missing` (avoiding AppleScript stalls on `Shared Albums`) and
  renders unrendered edited UUIDs via `--use-photos-export --use-photokit`.
- **Clean album names**: skips `Shared Albums` whose leaf name collides with a
  regular full-resolution album, and moves `__timeline__` out of `albums/`
  before uploading.
- **Server-side reconciliation**: `@immich/cli` skips `visibility: hidden` on
  pre-existing duplicates and hardcodes `isFavorite: false`, so `post-sync`
  resolves server `assetId`s via `POST /assets/bulk-upload-check`, updates flags
  via `PUT /assets`, stacks `RAW+JPEG` pairs via `POST /stacks` with the JPEG as
  `primaryAssetId`, and prunes paired RAWs from albums via
  `DELETE /albums/<id>/assets`.
