package immichsync

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

// rawExtensions lists RAW image extensions treated as secondary when stacking RAW+JPEG.
var rawExtensions = map[string]bool{
	".3fr": true, ".arw": true, ".cr2": true, ".cr3": true, ".crw": true,
	".dcr": true, ".dng": true, ".erf": true, ".iiq": true, ".k25": true,
	".kdc": true, ".mrw": true, ".nef": true, ".nrw": true, ".orf": true,
	".pef": true, ".raf": true, ".raw": true, ".rw2": true, ".rwl": true,
	".sr2": true, ".srf": true, ".srw": true, ".x3f": true,
}

// jpegCoverExtensions lists rendered cover extensions preferred as primaryAssetId.
var jpegCoverExtensions = map[string]bool{
	".jpg": true, ".jpeg": true, ".heic": true, ".heif": true, ".png": true,
}

// Syncer orchestrates Apple Photos -> Immich operations with injectable dependencies.
type Syncer struct {
	Runner CommandRunner
	Client *ImmichClient
}

// NewSyncer creates a Syncer with the real OS command runner.
func NewSyncer() *Syncer {
	return &Syncer{Runner: ExecRunner{}}
}

func (s *Syncer) runner() CommandRunner {
	if s.Runner != nil {
		return s.Runner
	}
	return ExecRunner{}
}

func (s *Syncer) client(opts CommonOptions) (*ImmichClient, AuthConfig, error) {
	cfg, err := LoadAuthConfig(opts.resolvedAuthPath())
	if err != nil {
		return nil, AuthConfig{}, err
	}
	if s.Client != nil {
		return s.Client, cfg, nil
	}
	return NewImmichClient(cfg), cfg, nil
}

// Preflight runs read-only checks on Immich server, APFS volume, missing/edited assets,
// overlapping Shared Albums, and counts of hidden/favorite/RAW+JPEG assets.
func (s *Syncer) Preflight(ctx context.Context, opts CommonOptions) (PreflightReport, error) {
	libPath := opts.resolvedLibrary()
	picDir := opts.resolvedPicturesDir()
	authPath := opts.resolvedAuthPath()

	report := PreflightReport{
		Library:  libPath,
		AuthPath: authPath,
	}

	var extraEnv []string
	if cfg, err := LoadAuthConfig(authPath); err == nil {
		extraEnv = noProxyEnv(cfg.URL)
	} else {
		report.Warnings = append(report.Warnings, fmt.Sprintf("auth config: %v", err))
	}

	vol, err := StatVolume(picDir, libPath)
	if err != nil {
		return report, fmt.Errorf("stat staging volume: %w", err)
	}
	report.Volume = vol
	if !vol.SameAsLib {
		report.Warnings = append(report.Warnings, "pictures staging directory is not on the same APFS volume as Photos library")
	}

	// 1. Check `immich server-info`.
	srvRes, err := s.runner().Run(ctx, opts.immichBin(), []string{"server-info"}, extraEnv)
	if err != nil {
		return report, fmt.Errorf("immich server-info failed: %w", err)
	}
	report.Server = ParseServerInfo(srvRes.Stdout)

	// 2. Missing assets classification.
	bin, args := opts.osxphotosCmd("query", "--missing", "--json")
	missRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return report, fmt.Errorf("osxphotos query --missing failed (check Full Disk Access): %w", err)
	}
	missing, err := ParseMissingPhotos(missRes.Stdout)
	if err != nil {
		return report, err
	}
	report.Missing = missing

	// 3. Edited assets lacking rendered derivatives.
	bin, args = opts.osxphotosCmd("query", "--edited", "--json")
	editRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return report, fmt.Errorf("osxphotos query --edited failed: %w", err)
	}
	edited, err := ParseEditedPhotos(editRes.Stdout)
	if err != nil {
		return report, err
	}
	report.Edited = edited

	// 4. Albums & Shared Album collisions.
	bin, args = opts.osxphotosCmd("albums", "--json")
	albRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return report, fmt.Errorf("osxphotos albums --json failed: %w", err)
	}
	albums, err := ParseAlbumsJSON(albRes.Stdout)
	if err != nil {
		return report, err
	}
	report.Albums = albums
	if len(albums.SharedOverlapping) > 0 {
		report.Warnings = append(report.Warnings,
			fmt.Sprintf("skipping %d Shared Album(s) overlapping regular album names: %s",
				len(albums.SharedOverlapping), strings.Join(albums.SharedOverlapping, ", ")))
	}

	// 5. Counts for post-sync planning.
	if n, err := queryCount(ctx, s.runner(), opts, "--hidden"); err == nil {
		report.HiddenCount = n
	}
	if n, err := queryCount(ctx, s.runner(), opts, "--favorite"); err == nil {
		report.FavoriteCount = n
	}
	if n, err := queryCount(ctx, s.runner(), opts, "--has-raw"); err == nil {
		report.RawPairCount = n
	}

	return report, nil
}

// Download pulls missing cloud originals into the local Photos library cache using PhotoKit.
func (s *Syncer) Download(ctx context.Context, opts CommonOptions) (DownloadReport, error) {
	bin, args := opts.osxphotosCmd("query", "--missing", "--json")
	missRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return DownloadReport{}, fmt.Errorf("query missing before download: %w", err)
	}
	beforeSummary, err := ParseMissingPhotos(missRes.Stdout)
	if err != nil {
		return DownloadReport{}, fmt.Errorf("parse missing before download: %w", err)
	}
	before := beforeSummary.Personal + beforeSummary.Shared + beforeSummary.SyndicatedSaved
	if before == 0 {
		return DownloadReport{BeforeMissing: 0, AfterMissing: 0, Downloaded: 0}, nil
	}

	picDir := opts.resolvedPicturesDir()
	tmpDir, err := os.MkdirTemp(picDir, ".immich-dl.")
	if err != nil {
		return DownloadReport{}, fmt.Errorf("create temp download dir under %s: %w", picDir, err)
	}
	defer os.RemoveAll(tmpDir)

	if beforeSummary.Personal+beforeSummary.Shared > 0 {
		bin, args = opts.osxphotosCmd(
			"export", tmpDir,
			"--not-syndicated",
			"--missing",
			"--download-missing",
			"--use-photokit",
			"--no-exportdb",
		)
		if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
			return DownloadReport{}, fmt.Errorf("osxphotos PhotoKit download failed: %w", err)
		}
	}

	if len(beforeSummary.SyndicatedSavedUUIDs) > 0 {
		dlArgs := []string{"export", tmpDir}
		for _, u := range beforeSummary.SyndicatedSavedUUIDs {
			dlArgs = append(dlArgs, "--uuid", u)
		}
		dlArgs = append(dlArgs,
			"--download-missing",
			"--use-photokit",
			"--no-exportdb",
		)
		bin, args = opts.osxphotosCmd(dlArgs...)
		if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
			return DownloadReport{}, fmt.Errorf("osxphotos PhotoKit download of saved syndicated assets failed: %w", err)
		}
	}

	bin, args = opts.osxphotosCmd("query", "--missing", "--json")
	afterRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return DownloadReport{}, fmt.Errorf("query missing after download: %w", err)
	}
	afterSummary, err := ParseMissingPhotos(afterRes.Stdout)
	if err != nil {
		return DownloadReport{}, fmt.Errorf("parse missing after download: %w", err)
	}
	after := afterSummary.Personal + afterSummary.Shared + afterSummary.SyndicatedSaved
	downloaded := max(before-after, 0)
	return DownloadReport{
		BeforeMissing: before,
		AfterMissing:  after,
		Downloaded:    downloaded,
	}, nil
}

// Export stages hardlinked albums, timeline, and hidden directories on the same APFS volume.
// Invariants: never combines --export-as-hardlink with --exiftool, --touch-file, or --download-missing;
// never passes --sidecar-drop-ext; never exports Shared Albums whose leaf name collides with a regular album.
func (s *Syncer) Export(ctx context.Context, opts ExportOptions) (ExportReport, error) {
	if strings.TrimSpace(opts.OutDir) == "" {
		return ExportReport{}, fmt.Errorf("--out directory is required")
	}
	libPath := opts.resolvedLibrary()
	if err := VerifySameVolume(opts.OutDir, libPath); err != nil {
		return ExportReport{}, err
	}

	albumsDir := filepath.Join(opts.OutDir, "albums")
	hiddenDir := filepath.Join(opts.OutDir, "hidden")
	timelineDir := filepath.Join(opts.OutDir, "timeline")
	if err := os.MkdirAll(albumsDir, 0o755); err != nil {
		return ExportReport{}, fmt.Errorf("mkdir albums: %w", err)
	}
	if err := os.MkdirAll(hiddenDir, 0o755); err != nil {
		return ExportReport{}, fmt.Errorf("mkdir hidden: %w", err)
	}

	// Determine non-overlapping Shared Albums and unrendered edited UUIDs.
	bin, args := opts.osxphotosCmd("albums", "--json")
	albRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return ExportReport{}, fmt.Errorf("osxphotos albums --json: %w", err)
	}
	albumSummary, err := ParseAlbumsJSON(albRes.Stdout)
	if err != nil {
		return ExportReport{}, err
	}

	bin, args = opts.osxphotosCmd("query", "--edited", "--json")
	editRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return ExportReport{}, fmt.Errorf("osxphotos query --edited: %w", err)
	}
	editedSummary, err := ParseEditedPhotos(editRes.Stdout)
	if err != nil {
		return ExportReport{}, err
	}

	// 1. Non-hidden, non-shared assets -> albums/ (with __timeline__ for albumless items).
	bin, args = opts.osxphotosCmd(
		"export", albumsDir,
		"--not-hidden",
		"--not-shared",
		"--skip-original-if-edited",
		"--export-as-hardlink",
		"--sidecar", "xmp",
		"--no-exportdb",
		"--directory", "{folder_album,__timeline__}",
	)
	if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
		return ExportReport{}, fmt.Errorf("export regular albums/timeline: %w", err)
	}

	// 2. Non-overlapping Shared Albums only.
	if len(albumSummary.SharedNonOverlapping) > 0 {
		sharedArgs := []string{"export", albumsDir, "--shared"}
		for _, name := range albumSummary.SharedNonOverlapping {
			sharedArgs = append(sharedArgs, "--album", name)
		}
		sharedArgs = append(sharedArgs,
			"--export-as-hardlink",
			"--sidecar", "xmp",
			"--no-exportdb",
			"--directory", "{album}",
		)
		bin, args = opts.osxphotosCmd(sharedArgs...)
		if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
			return ExportReport{}, fmt.Errorf("export non-overlapping shared albums: %w", err)
		}
	}

	renderedSet := make(map[string]struct{})

	// 3. Render any unrendered visible edited derivatives via PhotoKit before moving __timeline__.
	if len(editedSummary.UnrenderedVisibleUUIDs) > 0 {
		editArgs := []string{"export", albumsDir}
		for _, u := range editedSummary.UnrenderedVisibleUUIDs {
			editArgs = append(editArgs, "--uuid", u)
			renderedSet[u] = struct{}{}
		}
		editArgs = append(editArgs,
			"--skip-original-if-edited",
			"--use-photos-export",
			"--use-photokit",
			"--sidecar", "xmp",
			"--no-exportdb",
			"--directory", "{folder_album,__timeline__}",
		)
		bin, args = opts.osxphotosCmd(editArgs...)
		if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
			return ExportReport{}, fmt.Errorf("export unrendered visible edited assets: %w", err)
		}
	}

	// 3b. Render unrendered Shared Album edited derivatives ONLY into non-overlapping Shared Albums.
	if len(editedSummary.UnrenderedShared) > 0 && len(albumSummary.SharedNonOverlapping) > 0 {
		allowedShared := make(map[string]bool, len(albumSummary.SharedNonOverlapping))
		for _, name := range albumSummary.SharedNonOverlapping {
			allowedShared[name] = true
		}
		bySharedAlbum := make(map[string][]string)
		for _, item := range editedSummary.UnrenderedShared {
			for _, alb := range item.Albums {
				if allowedShared[alb] {
					bySharedAlbum[alb] = append(bySharedAlbum[alb], item.UUID)
					renderedSet[item.UUID] = struct{}{}
				}
			}
		}
		for _, alb := range albumSummary.SharedNonOverlapping {
			uuids := bySharedAlbum[alb]
			if len(uuids) == 0 {
				continue
			}
			targetAlbumDir := filepath.Join(albumsDir, filepath.FromSlash(alb))
			if err := os.MkdirAll(targetAlbumDir, 0o755); err != nil {
				return ExportReport{}, fmt.Errorf("mkdir shared album %s: %w", alb, err)
			}
			sharedEditArgs := []string{"export", targetAlbumDir}
			for _, u := range uuids {
				sharedEditArgs = append(sharedEditArgs, "--uuid", u)
			}
			sharedEditArgs = append(sharedEditArgs,
				"--skip-original-if-edited",
				"--use-photos-export",
				"--use-photokit",
				"--sidecar", "xmp",
				"--no-exportdb",
			)
			bin, args = opts.osxphotosCmd(sharedEditArgs...)
			if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
				return ExportReport{}, fmt.Errorf("export unrendered shared edited assets for %s: %w", alb, err)
			}
		}
	}

	// Move albums/__timeline__ -> timeline/ (merging if timeline/ already exists).
	rawTimeline := filepath.Join(albumsDir, "__timeline__")
	if info, err := os.Stat(rawTimeline); err == nil && info.IsDir() {
		if err := moveDirMerge(rawTimeline, timelineDir); err != nil {
			return ExportReport{}, fmt.Errorf("move __timeline__ to timeline: %w", err)
		}
	}

	// 4. Hidden assets -> hidden/.
	bin, args = opts.osxphotosCmd(
		"export", hiddenDir,
		"--hidden",
		"--skip-original-if-edited",
		"--export-as-hardlink",
		"--sidecar", "xmp",
		"--no-exportdb",
	)
	if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
		return ExportReport{}, fmt.Errorf("export hidden assets: %w", err)
	}

	// 4b. Render any unrendered hidden edited derivatives directly into hidden/.
	if len(editedSummary.UnrenderedHiddenUUIDs) > 0 {
		hiddenEditArgs := []string{"export", hiddenDir}
		for _, u := range editedSummary.UnrenderedHiddenUUIDs {
			hiddenEditArgs = append(hiddenEditArgs, "--uuid", u)
			renderedSet[u] = struct{}{}
		}
		hiddenEditArgs = append(hiddenEditArgs,
			"--skip-original-if-edited",
			"--use-photos-export",
			"--use-photokit",
			"--sidecar", "xmp",
			"--no-exportdb",
		)
		bin, args = opts.osxphotosCmd(hiddenEditArgs...)
		if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
			return ExportReport{}, fmt.Errorf("export unrendered hidden edited assets: %w", err)
		}
	}

	return ExportReport{
		OutDir:               opts.OutDir,
		HasHidden:            dirHasFiles(hiddenDir),
		HasTimeline:          dirHasFiles(timelineDir),
		HasAlbums:            dirHasFiles(albumsDir),
		SharedAlbumsExported: albumSummary.SharedNonOverlapping,
		SharedAlbumsSkipped:  albumSummary.SharedOverlapping,
		RenderedEditedUUIDs:  sortedKeys(renderedSet),
	}, nil
}

// PostSync reconciles server-side Hidden/Favorite flags and stacks RAW+JPEG pairs
// (with JPEG as cover and RAW removed from shared albums).
func (s *Syncer) PostSync(ctx context.Context, opts PostSyncOptions) (PostSyncReport, error) {
	client, _, err := s.client(opts.CommonOptions)
	if err != nil {
		return PostSyncReport{}, err
	}

	report := PostSyncReport{DryRun: opts.DryRun}
	picDir := opts.resolvedPicturesDir()
	if err := VerifySameVolume(picDir, opts.resolvedLibrary()); err != nil {
		return report, err
	}

	if !opts.NoFlags {
		hiddenRes, err := s.syncFlagSet(ctx, client, opts.CommonOptions, picDir, "--hidden", "hidden", opts.DryRun)
		if err != nil {
			return report, fmt.Errorf("sync hidden flags: %w", err)
		}
		report.Hidden = &hiddenRes

		favRes, err := s.syncFlagSet(ctx, client, opts.CommonOptions, picDir, "--favorite", "favorite", opts.DryRun)
		if err != nil {
			return report, fmt.Errorf("sync favorite flags: %w", err)
		}
		report.Favorites = &favRes
	}

	if !opts.NoStack {
		stackRes, err := s.syncRawStacks(ctx, client, opts.CommonOptions, picDir, opts.DryRun)
		if err != nil {
			return report, fmt.Errorf("sync RAW+JPEG stacks: %w", err)
		}
		report.Stacks = &stackRes
	}

	return report, nil
}

func (s *Syncer) syncFlagSet(ctx context.Context, client *ImmichClient, opts CommonOptions, picDir, queryFlag, mode string, dryRun bool) (FlagSyncResult, error) {
	tmpDir, err := os.MkdirTemp(picDir, ".immich-flag.")
	if err != nil {
		return FlagSyncResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	bin, args := opts.osxphotosCmd(
		"export", tmpDir,
		queryFlag,
		"--not-shared",
		"--skip-original-if-edited",
		"--export-as-hardlink",
		"--no-exportdb",
	)
	if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
		return FlagSyncResult{}, err
	}

	// Also render any unrendered personal/saved-syndicated edited derivatives in this flag set via PhotoKit
	// so BulkUploadCheck matches pre-existing server duplicates of rendered derivatives.
	bin, args = opts.osxphotosCmd("query", queryFlag, "--edited", "--json")
	editRes, err := s.runner().Run(ctx, bin, args, nil)
	if err != nil {
		return FlagSyncResult{}, fmt.Errorf("osxphotos query %s --edited: %w", queryFlag, err)
	}
	editedSummary, err := ParseEditedPhotos(editRes.Stdout)
	if err != nil {
		return FlagSyncResult{}, err
	}
	var renderUUIDs []string
	if mode == "hidden" {
		renderUUIDs = editedSummary.UnrenderedHiddenUUIDs
	} else {
		renderUUIDs = append(renderUUIDs, editedSummary.UnrenderedVisibleUUIDs...)
		renderUUIDs = append(renderUUIDs, editedSummary.UnrenderedHiddenUUIDs...)
		if len(editedSummary.UnrenderedShared) > 0 {
			albBin, albArgs := opts.osxphotosCmd("albums", "--json")
			if albRes, albErr := s.runner().Run(ctx, albBin, albArgs, nil); albErr == nil {
				if albSummary, pErr := ParseAlbumsJSON(albRes.Stdout); pErr == nil && len(albSummary.SharedNonOverlapping) > 0 {
					allowed := make(map[string]bool, len(albSummary.SharedNonOverlapping))
					for _, name := range albSummary.SharedNonOverlapping {
						allowed[name] = true
					}
					for _, item := range editedSummary.UnrenderedShared {
						for _, alb := range item.Albums {
							if allowed[alb] {
								renderUUIDs = append(renderUUIDs, item.UUID)
								break
							}
						}
					}
				}
			}
		}
		sort.Strings(renderUUIDs)
	}
	if len(renderUUIDs) > 0 {
		editArgs := []string{"export", tmpDir}
		for _, u := range renderUUIDs {
			editArgs = append(editArgs, "--uuid", u)
		}
		editArgs = append(editArgs,
			"--skip-original-if-edited",
			"--use-photos-export",
			"--use-photokit",
			"--no-exportdb",
		)
		bin, args = opts.osxphotosCmd(editArgs...)
		if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
			return FlagSyncResult{}, fmt.Errorf("export unrendered edited assets for %s: %w", queryFlag, err)
		}
	}

	files, err := collectMediaFiles(tmpDir)
	if err != nil {
		return FlagSyncResult{}, err
	}
	res := FlagSyncResult{ExportedFiles: len(files)}
	if len(files) == 0 {
		return res, nil
	}

	items, err := hashFilesConcurrently(files)
	if err != nil {
		return res, err
	}
	checkResults, err := client.BulkUploadCheck(ctx, items)
	if err != nil {
		return res, err
	}

	idSet := make(map[string]struct{})
	for _, r := range checkResults {
		if r.AssetID != "" {
			idSet[r.AssetID] = struct{}{}
		}
	}
	ids := sortedKeys(idSet)
	res.MatchedAssets = len(ids)
	if dryRun || len(ids) == 0 {
		return res, nil
	}

	switch mode {
	case "hidden":
		if err := client.UpdateAssetsVisibility(ctx, ids, "hidden"); err != nil {
			return res, err
		}
	case "favorite":
		if err := client.UpdateAssetsFavorite(ctx, ids, true); err != nil {
			return res, err
		}
	}
	res.UpdatedAssets = len(ids)
	return res, nil
}

// RawPair represents a matched [JPEG cover, RAW] server asset pair.
type RawPair struct {
	UUID       string
	JPGAssetID string
	RAWAssetID string
}

func (s *Syncer) syncRawStacks(ctx context.Context, client *ImmichClient, opts CommonOptions, picDir string, dryRun bool) (StackSyncResult, error) {
	tmpDir, err := os.MkdirTemp(picDir, ".immich-raw.")
	if err != nil {
		return StackSyncResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	bin, args := opts.osxphotosCmd(
		"export", tmpDir,
		"--has-raw",
		"--skip-original-if-edited",
		"--export-as-hardlink",
		"--no-exportdb",
		"--filename", "{uuid}",
	)
	if _, err := s.runner().Run(ctx, bin, args, nil); err != nil {
		return StackSyncResult{}, err
	}

	files, err := collectMediaFiles(tmpDir)
	if err != nil {
		return StackSyncResult{}, err
	}
	res := StackSyncResult{ExportedFiles: len(files)}
	if len(files) == 0 {
		return res, nil
	}

	items, err := hashFilesConcurrently(files)
	if err != nil {
		return res, err
	}
	checkResults, err := client.BulkUploadCheck(ctx, items)
	if err != nil {
		return res, err
	}

	pathToAsset := make(map[string]string, len(checkResults))
	for _, r := range checkResults {
		if r.AssetID != "" {
			pathToAsset[r.ID] = r.AssetID
		}
	}

	pairs := GroupRawPairs(files, pathToAsset)
	res.PairedUUIDs = len(pairs)
	if len(pairs) == 0 {
		return res, nil
	}

	// Fetch existing stacks so already-stacked assets are skipped idempotently.
	existingStacks, err := client.ListStacks(ctx)
	if err != nil {
		return res, err
	}
	stackedAssets := make(map[string]bool)
	for _, st := range existingStacks {
		if st.PrimaryAssetID != "" {
			stackedAssets[st.PrimaryAssetID] = true
		}
		for _, a := range st.Assets {
			stackedAssets[a.ID] = true
		}
	}

	for _, p := range pairs {
		if stackedAssets[p.JPGAssetID] || stackedAssets[p.RAWAssetID] {
			res.StacksAlreadyExist++
			continue
		}
		if !dryRun {
			if err := client.CreateStack(ctx, []string{p.JPGAssetID, p.RAWAssetID}); err != nil {
				return res, err
			}
		}
		res.StacksCreated++
	}

	// Remove paired RAW assets from albums that already contain their JPEG cover.
	rawToJPG := make(map[string]string, len(pairs))
	for _, p := range pairs {
		rawToJPG[p.RAWAssetID] = p.JPGAssetID
	}
	albums, err := client.ListAlbums(ctx)
	if err != nil {
		return res, err
	}
	for _, alb := range albums {
		detail, err := client.GetAlbum(ctx, alb.ID)
		if err != nil {
			return res, err
		}
		present := make(map[string]bool, len(detail.Assets))
		for _, a := range detail.Assets {
			present[a.ID] = true
		}
		var toRemove []string
		for _, a := range detail.Assets {
			if jpgID, isPairedRaw := rawToJPG[a.ID]; isPairedRaw && present[jpgID] {
				toRemove = append(toRemove, a.ID)
			}
		}
		if len(toRemove) == 0 {
			continue
		}
		sort.Strings(toRemove)
		if !dryRun {
			if err := client.RemoveAssetsFromAlbum(ctx, alb.ID, toRemove); err != nil {
				return res, err
			}
		}
		res.AlbumsTouched++
		res.AlbumRawPruned += len(toRemove)
	}

	return res, nil
}

// GroupRawPairs groups exported `{uuid}.<ext>` files into [JPEG cover, RAW] server asset pairs.
func GroupRawPairs(files []string, pathToAsset map[string]string) []RawPair {
	type bucket struct {
		jpg string
		raw string
	}
	byUUID := make(map[string]*bucket)
	for _, f := range files {
		assetID := pathToAsset[f]
		if assetID == "" {
			continue
		}
		base := filepath.Base(f)
		ext := strings.ToLower(filepath.Ext(base))
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		if len(stem) < 36 {
			continue
		}
		uuid := stem[:36]
		b := byUUID[uuid]
		if b == nil {
			b = &bucket{}
			byUUID[uuid] = b
		}
		switch {
		case rawExtensions[ext]:
			if b.raw == "" {
				b.raw = assetID
			}
		case jpegCoverExtensions[ext]:
			if b.jpg == "" {
				b.jpg = assetID
			}
		}
	}

	uuids := make([]string, 0, len(byUUID))
	for u := range byUUID {
		uuids = append(uuids, u)
	}
	sort.Strings(uuids)

	var pairs []RawPair
	for _, u := range uuids {
		b := byUUID[u]
		if b.jpg != "" && b.raw != "" && b.jpg != b.raw {
			pairs = append(pairs, RawPair{
				UUID:       u,
				JPGAssetID: b.jpg,
				RAWAssetID: b.raw,
			})
		}
	}
	return pairs
}

// Run executes the full Apple Photos -> Immich sync pipeline.
func (s *Syncer) Run(ctx context.Context, opts RunOptions) (RunReport, error) {
	report := RunReport{DryRun: opts.DryRun}

	preflight, err := s.Preflight(ctx, opts.CommonOptions)
	if err != nil {
		return report, err
	}
	report.Preflight = preflight

	if opts.DryRun {
		return report, nil
	}

	// Step 2: Download missing cloud originals unless skipped.
	needDownload := preflight.Missing.Personal + preflight.Missing.Shared + preflight.Missing.SyndicatedSaved
	if !opts.SkipDownload && needDownload > 0 {
		dl, err := s.Download(ctx, opts.CommonOptions)
		if err != nil {
			return report, err
		}
		report.Download = &dl
	}

	// Step 3: Stage hardlinked export on the same APFS volume.
	picDir := opts.resolvedPicturesDir()
	stagingDir, err := os.MkdirTemp(picDir, ".immich-export.")
	if err != nil {
		return report, fmt.Errorf("create staging dir under %s: %w", picDir, err)
	}
	report.StagingDir = stagingDir

	exp, err := s.Export(ctx, ExportOptions{
		CommonOptions: opts.CommonOptions,
		OutDir:        stagingDir,
	})
	if err != nil {
		if !opts.KeepStaging {
			if rerr := os.RemoveAll(stagingDir); rerr == nil {
				report.StagingCleaned = true
				return report, fmt.Errorf("export failed (staging cleaned at %s): %w", stagingDir, err)
			}
		}
		return report, fmt.Errorf("export failed (staging preserved at %s): %w", stagingDir, err)
	}
	report.Export = &exp

	// Step 4: Upload hidden -> timeline -> albums.
	var extraEnv []string
	if cfg, err := LoadAuthConfig(opts.resolvedAuthPath()); err == nil {
		extraEnv = noProxyEnv(cfg.URL)
	}

	type stageSpec struct {
		name      string
		dir       string
		hasFiles  bool
		extraArgs []string
	}
	stages := []stageSpec{
		{name: "hidden", dir: filepath.Join(stagingDir, "hidden"), hasFiles: exp.HasHidden, extraArgs: []string{"--visibility", "hidden"}},
		{name: "timeline", dir: filepath.Join(stagingDir, "timeline"), hasFiles: exp.HasTimeline},
		{name: "albums", dir: filepath.Join(stagingDir, "albums"), hasFiles: exp.HasAlbums, extraArgs: []string{"--album"}},
	}

	allUploadsOK := true
	for _, st := range stages {
		if !st.hasFiles {
			report.Uploads = append(report.Uploads, UploadStageResult{
				Stage:   st.name,
				Dir:     st.dir,
				Skipped: true,
			})
			continue
		}
		upArgs := []string{"upload", "--recursive", "--no-progress"}
		upArgs = append(upArgs, st.extraArgs...)
		upArgs = append(upArgs, st.dir)
		res, err := s.runner().Run(ctx, opts.immichBin(), upArgs, extraEnv)
		stageRes := UploadStageResult{
			Stage:    st.name,
			Dir:      st.dir,
			ExitCode: res.ExitCode,
		}
		report.Uploads = append(report.Uploads, stageRes)
		if err != nil {
			allUploadsOK = false
			return report, fmt.Errorf("upload stage %s failed (staging preserved at %s): %w", st.name, stagingDir, err)
		}
	}

	// Step 5: Post-sync Hidden/Favorite flags and RAW+JPEG stacks.
	if !opts.SkipPostSync {
		ps, err := s.PostSync(ctx, PostSyncOptions{
			CommonOptions: opts.CommonOptions,
			DryRun:        false,
		})
		if err != nil {
			return report, fmt.Errorf("post-sync failed (staging preserved at %s): %w", stagingDir, err)
		}
		report.PostSync = &ps
	}

	// Step 6: Verify server-info and clean up staging dir if all uploads succeeded.
	if srvRes, err := s.runner().Run(ctx, opts.immichBin(), []string{"server-info"}, extraEnv); err == nil {
		info := ParseServerInfo(srvRes.Stdout)
		report.ServerAfter = &info
	}

	if allUploadsOK && !opts.KeepStaging {
		if err := os.RemoveAll(stagingDir); err == nil {
			report.StagingCleaned = true
		}
	}

	return report, nil
}

func moveDirMerge(srcDir, dstDir string) error {
	dstInfo, err := os.Stat(dstDir)
	if os.IsNotExist(err) {
		return os.Rename(srcDir, dstDir)
	}
	if err != nil {
		return err
	}
	if !dstInfo.IsDir() {
		return fmt.Errorf("destination %s exists and is not a directory", dstDir)
	}

	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(srcDir, entry.Name())
		dstPath := filepath.Join(dstDir, entry.Name())
		if entry.IsDir() {
			subDstInfo, statErr := os.Stat(dstPath)
			if os.IsNotExist(statErr) {
				if err := os.Rename(srcPath, dstPath); err != nil {
					return err
				}
				continue
			}
			if statErr != nil {
				return statErr
			}
			if !subDstInfo.IsDir() {
				if err := os.Remove(dstPath); err != nil {
					return err
				}
				if err := os.Rename(srcPath, dstPath); err != nil {
					return err
				}
				continue
			}
			if err := moveDirMerge(srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if subDstInfo, lstatErr := os.Lstat(dstPath); lstatErr == nil && subDstInfo.IsDir() {
			if err := os.RemoveAll(dstPath); err != nil {
				return err
			}
		}
		if err := os.Rename(srcPath, dstPath); err != nil {
			return err
		}
	}
	return os.Remove(srcDir)
}

func collectMediaFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") {
			return nil
		}
		if strings.EqualFold(filepath.Ext(name), ".xmp") {
			return nil
		}
		files = append(files, path)
		return nil
	})
	sort.Strings(files)
	return files, err
}

func dirHasFiles(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return fs.SkipAll
		}
		if !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

func hashFilesConcurrently(paths []string) ([]BulkUploadCheckItem, error) {
	workers := min(runtime.NumCPU(), 8)
	if workers < 1 {
		workers = 1
	}
	results := make([]BulkUploadCheckItem, len(paths))
	jobs := make(chan int, len(paths))
	for i := range paths {
		jobs <- i
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		firstErr error
		errOnce  sync.Once
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				sum, err := sha1FileHex(paths[idx])
				if err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				results[idx] = BulkUploadCheckItem{
					ID:       paths[idx],
					Checksum: sum,
				}
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

func sha1FileHex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("open %s: %w", path, err)
	}
	defer f.Close()
	h := sha1.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("hash %s: %w", path, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
