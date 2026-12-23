package immichsync

import (
	"fmt"
	"strings"
)

// FormatPreflight renders a concise human-readable summary of PreflightReport.
func FormatPreflight(r PreflightReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Immich server: %s (v%s) — %d total (%d images, %d videos)\n",
		r.Server.URL, r.Server.Version, r.Server.Total, r.Server.Images, r.Server.Videos)
	fmt.Fprintf(&b, "Volume:        %s (%.2f GiB avail / %.2f GiB total, same_volume=%v)\n",
		r.Volume.Path, r.Volume.AvailGiB, r.Volume.TotalGiB, r.Volume.SameAsLib)
	fmt.Fprintf(&b, "Missing:       %d total (personal=%d, shared=%d, syndicated_saved=%d, syndicated_unsaved=%d)\n",
		r.Missing.Total, r.Missing.Personal, r.Missing.Shared, r.Missing.SyndicatedSaved, r.Missing.SyndicatedUnsaved)
	fmt.Fprintf(&b, "Edited:        %d total (missing_path_edited=%d)\n",
		r.Edited.Total, r.Edited.MissingPathEdited)
	fmt.Fprintf(&b, "Albums:        %d regular, %d shared (%d non-overlapping, %d overlapping)\n",
		r.Albums.RegularCount, r.Albums.SharedCount, len(r.Albums.SharedNonOverlapping), len(r.Albums.SharedOverlapping))
	fmt.Fprintf(&b, "Post-sync:     hidden=%d, favorite=%d, raw_pairs=%d\n",
		r.HiddenCount, r.FavoriteCount, r.RawPairCount)
	for _, w := range r.Warnings {
		fmt.Fprintf(&b, "Warning:       %s\n", w)
	}
	return b.String()
}

// FormatDownload renders a concise summary of DownloadReport.
func FormatDownload(r DownloadReport) string {
	return fmt.Sprintf("PhotoKit download: before=%d missing, downloaded=%d, remaining=%d\n",
		r.BeforeMissing, r.Downloaded, r.AfterMissing)
}

// FormatExport renders a concise summary of ExportReport.
func FormatExport(r ExportReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Export staged: %s\n", r.OutDir)
	fmt.Fprintf(&b, "  hidden=%v, timeline=%v, albums=%v\n", r.HasHidden, r.HasTimeline, r.HasAlbums)
	fmt.Fprintf(&b, "  shared_exported=%d, shared_skipped=%d, rendered_edited=%d\n",
		len(r.SharedAlbumsExported), len(r.SharedAlbumsSkipped), len(r.RenderedEditedUUIDs))
	return b.String()
}

// FormatPostSync renders a concise summary of PostSyncReport.
func FormatPostSync(r PostSyncReport) string {
	var b strings.Builder
	if r.DryRun {
		b.WriteString("Post-sync (dry-run):\n")
	} else {
		b.WriteString("Post-sync:\n")
	}
	if r.Hidden != nil {
		fmt.Fprintf(&b, "  Hidden:    exported=%d, matched=%d, updated=%d\n",
			r.Hidden.ExportedFiles, r.Hidden.MatchedAssets, r.Hidden.UpdatedAssets)
	}
	if r.Favorites != nil {
		fmt.Fprintf(&b, "  Favorites: exported=%d, matched=%d, updated=%d\n",
			r.Favorites.ExportedFiles, r.Favorites.MatchedAssets, r.Favorites.UpdatedAssets)
	}
	if r.Stacks != nil {
		fmt.Fprintf(&b, "  RAW+JPEG:  files=%d, pairs=%d, created=%d, existing=%d, album_raw_pruned=%d (albums=%d)\n",
			r.Stacks.ExportedFiles, r.Stacks.PairedUUIDs, r.Stacks.StacksCreated,
			r.Stacks.StacksAlreadyExist, r.Stacks.AlbumRawPruned, r.Stacks.AlbumsTouched)
	}
	return b.String()
}

// FormatRun renders a concise summary of RunReport.
func FormatRun(r RunReport) string {
	var b strings.Builder
	b.WriteString(FormatPreflight(r.Preflight))
	if r.DryRun {
		b.WriteString("Dry-run: no downloads, exports, uploads, or server updates executed.\n")
		return b.String()
	}
	if r.Download != nil {
		b.WriteString(FormatDownload(*r.Download))
	}
	if r.Export != nil {
		b.WriteString(FormatExport(*r.Export))
	}
	for _, u := range r.Uploads {
		if u.Skipped {
			fmt.Fprintf(&b, "Upload %-8s skipped (empty)\n", u.Stage+":")
		} else {
			fmt.Fprintf(&b, "Upload %-8s exit=%d (%s)\n", u.Stage+":", u.ExitCode, u.Dir)
		}
	}
	if r.PostSync != nil {
		b.WriteString(FormatPostSync(*r.PostSync))
	}
	if r.ServerAfter != nil {
		fmt.Fprintf(&b, "Server after:  %d total (%d images, %d videos)\n",
			r.ServerAfter.Total, r.ServerAfter.Images, r.ServerAfter.Videos)
	}
	if r.StagingDir != "" {
		if r.StagingCleaned {
			fmt.Fprintf(&b, "Staging:       cleaned (%s)\n", r.StagingDir)
		} else {
			fmt.Fprintf(&b, "Staging:       preserved (%s)\n", r.StagingDir)
		}
	}
	return b.String()
}
