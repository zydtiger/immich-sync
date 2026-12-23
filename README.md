# immich-sync

`immich-sync` is an invariant-enforcing macOS CLI that exports an Apple Photos
library (`Photos Library.photoslibrary`) and uploads it to [Immich](https://immich.app/)
while preserving edits, Live Photos, stacked `RAW+JPEG` pairs, XMP metadata,
`Hidden` visibility, `Favorites`, and clean unprefixed album names.

## Prerequisites (macOS)

- **macOS on APFS** with an Apple Photos library (defaults to
  `~/Pictures/Photos Library.photoslibrary`).
- **`osxphotos`**: installed on `PATH` or runnable via `uvx` (use `--offline`
  when `osxphotos` is already cached in `uvx` and PyPI access is unavailable).
- **`@immich/cli`**: `immich` executable on `PATH`, authenticated via
  `~/.config/immich/auth.yml` (override with `--auth PATH`).
- **macOS permissions**:
  - **Full Disk Access** for the terminal or runner so `osxphotos` can read
    `Photos Library.photoslibrary/database/Photos.sqlite`.
  - **Photos** permission in an active macOS user session for PhotoKit
    downloads of missing iCloud originals and unrendered edited derivatives.

## Installation

### Nix profile

```sh
nix profile install github:zydtiger/immich-sync
```

### Nix flake input

```nix
{
  inputs.immich-sync.url = "github:zydtiger/immich-sync";
}
```

Use `inputs.immich-sync.packages.${system}.default` (supports `aarch64-darwin`
and `x86_64-darwin`).

### Build from source

Requires Go `1.27+`:

```sh
go build -o bin/immich-sync ./cmd/immich-sync
```

## Usage

All subcommands accept common flags:
`--library PATH`, `--auth PATH`, `--pictures-dir DIR`, `--offline`, and `--json`.

### `preflight`

Read-only check of Immich connectivity, APFS volume free space, missing iCloud
originals (`personal`, `shared`, `syndicated_unsaved`), edited assets lacking
rendered derivatives, overlapping `Shared Albums`, and counts of `Hidden`,
`Favorites`, and `RAW+JPEG` pairs:

```sh
immich-sync preflight [--offline] [--json]
```

### `download`

Download missing cloud originals into the local Photos library via PhotoKit:

```sh
immich-sync download [--offline] [--json]
```

### `export`

Stage an APFS hardlinked export tree (`hidden/`, `timeline/`, `albums/`) on the
same APFS volume as the Photos library:

```sh
immich-sync export --out "$HOME/Pictures/.immich-export.manual" [--offline] [--json]
```

### `post-sync`

Idempotently reconcile server-side `Hidden`/`Favorite` flags, stack `RAW+JPEG`
pairs (JPEG as primary cover), and prune paired RAWs from Immich albums:

```sh
immich-sync post-sync [--no-flags] [--no-stack] [--dry-run] [--json]
```

### `run`

Run the full pipeline (`preflight` -> `download` -> `export` -> `immich upload`
-> `post-sync` -> `immich server-info` verification -> staging cleanup on zero
upload failures):

```sh
immich-sync run [--skip-download] [--skip-post-sync] [--keep-staging] [--dry-run] [--json]
```

## Enforced invariants

- **Never uploads raw `originals/` directly**: avoids leaking `Recently Deleted`
  and `Hidden` assets into the main timeline and preserves `Photos.sqlite`
  edits, metadata, and albums.
- **Same-volume APFS hardlinks**: verifies `st_dev` matches the Photos library
  before staging and never combines `--export-as-hardlink` with `--exiftool`,
  `--touch-file`, or `--sidecar-drop-ext`, preserving `${filepath}.xmp` sidecars.
- **PhotoKit downloads**: always pairs `--download-missing` with
  `--use-photokit` and renders unrendered edited UUIDs via
  `--use-photos-export --use-photokit`.
- **Clean album names**: skips `Shared Albums` whose leaf name collides with a
  regular full-resolution album and moves `__timeline__` out of `albums/` before
  uploading.
- **Server-side reconciliation**: works around `@immich/cli` limitations by
  resolving server asset IDs via `POST /assets/bulk-upload-check`, updating
  visibility and favorite flags via `PUT /assets`, stacking `RAW+JPEG` pairs via
  `POST /stacks`, and removing paired RAWs from albums via
  `DELETE /albums/<id>/assets`.

## License

[MIT](LICENSE)
