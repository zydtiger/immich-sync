package immichsync

// CommonOptions holds shared configuration across subcommands.
type CommonOptions struct {
	Library      string
	AuthPath     string
	PicturesDir  string
	Offline      bool
	OSXPhotosBin string
	ImmichBin    string
}

// AuthConfig holds the Immich server URL and API key parsed from auth.yml.
type AuthConfig struct {
	URL string `json:"url"`
	Key string `json:"-"`
}

// ServerInfo holds parsed output from `immich server-info`.
type ServerInfo struct {
	URL     string `json:"url,omitempty"`
	Version string `json:"version,omitempty"`
	Images  int    `json:"images"`
	Videos  int    `json:"videos"`
	Total   int    `json:"total"`
}

// VolumeInfo holds APFS/filesystem space info for the staging volume.
type VolumeInfo struct {
	Path      string  `json:"path"`
	DeviceID  uint64  `json:"device_id"`
	TotalGiB  float64 `json:"total_gib"`
	FreeGiB   float64 `json:"free_gib"`
	AvailGiB  float64 `json:"avail_gib"`
	SameAsLib bool    `json:"same_volume_as_library"`
}

// MissingSummary classifies cloud-only / missing assets.
type MissingSummary struct {
	Total                int      `json:"total"`
	Personal             int      `json:"personal"`
	Shared               int      `json:"shared"`
	SyndicatedSaved      int      `json:"syndicated_saved"`
	SyndicatedUnsaved    int      `json:"syndicated_unsaved"`
	SyndicatedSavedUUIDs []string `json:"syndicated_saved_uuids,omitempty"`
}

// SharedEditedAsset tracks an unrendered edited photo in iCloud Shared Albums with its album names.
type SharedEditedAsset struct {
	UUID   string   `json:"uuid"`
	Albums []string `json:"albums,omitempty"`
}

// EditedSummary reports edited assets and any lacking rendered derivatives.
type EditedSummary struct {
	Total                  int                 `json:"total"`
	MissingPathEdited      int                 `json:"missing_path_edited"`
	UnrenderedUUIDs        []string            `json:"unrendered_uuids,omitempty"`
	UnrenderedVisibleUUIDs []string            `json:"unrendered_visible_uuids,omitempty"`
	UnrenderedHiddenUUIDs  []string            `json:"unrendered_hidden_uuids,omitempty"`
	UnrenderedShared       []SharedEditedAsset `json:"unrendered_shared,omitempty"`
}

// AlbumSummary classifies regular albums vs Shared Albums and name collisions.
type AlbumSummary struct {
	RegularCount         int      `json:"regular_count"`
	SharedCount          int      `json:"shared_count"`
	SharedNonOverlapping []string `json:"shared_non_overlapping,omitempty"`
	SharedOverlapping    []string `json:"shared_overlapping,omitempty"`
}

// PreflightReport is the structured result of `immich-sync preflight`.
type PreflightReport struct {
	Library       string         `json:"library"`
	AuthPath      string         `json:"auth_path"`
	Server        ServerInfo     `json:"server"`
	Volume        VolumeInfo     `json:"volume"`
	Missing       MissingSummary `json:"missing"`
	Edited        EditedSummary  `json:"edited"`
	Albums        AlbumSummary   `json:"albums"`
	HiddenCount   int            `json:"hidden_count"`
	FavoriteCount int            `json:"favorite_count"`
	RawPairCount  int            `json:"raw_pair_count"`
	Warnings      []string       `json:"warnings,omitempty"`
}

// DownloadReport is the structured result of `immich-sync download`.
type DownloadReport struct {
	BeforeMissing int `json:"before_missing"`
	AfterMissing  int `json:"after_missing"`
	Downloaded    int `json:"downloaded"`
}

// ExportOptions configures `immich-sync export`.
type ExportOptions struct {
	CommonOptions
	OutDir string
}

// ExportReport is the structured result of `immich-sync export`.
type ExportReport struct {
	OutDir               string   `json:"out_dir"`
	HasHidden            bool     `json:"has_hidden"`
	HasTimeline          bool     `json:"has_timeline"`
	HasAlbums            bool     `json:"has_albums"`
	SharedAlbumsExported []string `json:"shared_albums_exported,omitempty"`
	SharedAlbumsSkipped  []string `json:"shared_albums_skipped,omitempty"`
	RenderedEditedUUIDs  []string `json:"rendered_edited_uuids,omitempty"`
}

// PostSyncOptions configures `immich-sync post-sync`.
type PostSyncOptions struct {
	CommonOptions
	NoFlags bool
	NoStack bool
	DryRun  bool
}

// FlagSyncResult summarizes Hidden or Favorite flag updates.
type FlagSyncResult struct {
	ExportedFiles int `json:"exported_files"`
	MatchedAssets int `json:"matched_assets"`
	UpdatedAssets int `json:"updated_assets"`
}

// StackSyncResult summarizes RAW+JPEG stacking and album cleanup.
type StackSyncResult struct {
	ExportedFiles      int `json:"exported_files"`
	PairedUUIDs        int `json:"paired_uuids"`
	StacksCreated      int `json:"stacks_created"`
	StacksAlreadyExist int `json:"stacks_already_exist"`
	AlbumRawPruned     int `json:"album_raw_pruned"`
	AlbumsTouched      int `json:"albums_touched"`
}

// PostSyncReport is the structured result of `immich-sync post-sync`.
type PostSyncReport struct {
	DryRun    bool             `json:"dry_run"`
	Hidden    *FlagSyncResult  `json:"hidden,omitempty"`
	Favorites *FlagSyncResult  `json:"favorites,omitempty"`
	Stacks    *StackSyncResult `json:"stacks,omitempty"`
}

// UploadStageResult reports one `immich upload` invocation.
type UploadStageResult struct {
	Stage    string `json:"stage"`
	Dir      string `json:"dir"`
	Skipped  bool   `json:"skipped"`
	ExitCode int    `json:"exit_code"`
}

// RunOptions configures `immich-sync run`.
type RunOptions struct {
	CommonOptions
	SkipDownload bool
	SkipPostSync bool
	KeepStaging  bool
	DryRun       bool
}

// RunReport is the structured result of `immich-sync run`.
type RunReport struct {
	DryRun         bool                `json:"dry_run"`
	Preflight      PreflightReport     `json:"preflight"`
	Download       *DownloadReport     `json:"download,omitempty"`
	Export         *ExportReport       `json:"export,omitempty"`
	Uploads        []UploadStageResult `json:"uploads,omitempty"`
	PostSync       *PostSyncReport     `json:"post_sync,omitempty"`
	ServerAfter    *ServerInfo         `json:"server_after,omitempty"`
	StagingDir     string              `json:"staging_dir,omitempty"`
	StagingCleaned bool                `json:"staging_cleaned"`
}
