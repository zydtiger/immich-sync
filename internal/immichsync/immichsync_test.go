package immichsync

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestParseAuthYAML(t *testing.T) {
	t.Run("block scalar key", func(t *testing.T) {
		raw := "url: http://immich.internal:2283/api/\nkey: |-\n  secret-api-key-123\n"
		cfg, err := ParseAuthYAML(raw)
		if err != nil {
			t.Fatalf("ParseAuthYAML error: %v", err)
		}
		if cfg.URL != "http://immich.internal:2283/api" {
			t.Fatalf("URL = %q", cfg.URL)
		}
		if cfg.Key != "secret-api-key-123" {
			t.Fatalf("Key = %q", cfg.Key)
		}
	})

	t.Run("inline quoted values", func(t *testing.T) {
		raw := "url: \"http://immich.internal:2283/api\"\nkey: 'inline-key'\n"
		cfg, err := ParseAuthYAML(raw)
		if err != nil {
			t.Fatalf("ParseAuthYAML error: %v", err)
		}
		if cfg.URL != "http://immich.internal:2283/api" || cfg.Key != "inline-key" {
			t.Fatalf("unexpected cfg: %+v", cfg)
		}
	})

	t.Run("missing key fails", func(t *testing.T) {
		if _, err := ParseAuthYAML("url: http://immich.internal:2283/api\n"); err == nil {
			t.Fatal("expected error for missing key")
		}
	})
}

func TestParseMissingEditedAndAlbums(t *testing.T) {
	missingJSON := `[
		{"uuid":"u1","shared":false,"syndicated":false,"saved_to_library":false},
		{"uuid":"u2","shared":true,"syndicated":false,"saved_to_library":false},
		{"uuid":"u3","shared":false,"syndicated":true,"saved_to_library":false},
		{"uuid":"u4","shared":false,"syndicated":true,"saved_to_library":true}
	]`
	miss, err := ParseMissingPhotos(missingJSON)
	if err != nil {
		t.Fatalf("ParseMissingPhotos: %v", err)
	}
	wantMiss := MissingSummary{
		Total:                4,
		Personal:             1,
		Shared:               1,
		SyndicatedSaved:      1,
		SyndicatedUnsaved:    1,
		SyndicatedSavedUUIDs: []string{"u4"},
	}
	if !reflect.DeepEqual(miss, wantMiss) {
		t.Fatalf("missing = %+v, want %+v", miss, wantMiss)
	}
	if formatted := FormatPreflight(PreflightReport{Missing: miss}); !strings.Contains(formatted, "syndicated_saved=1") {
		t.Fatalf("FormatPreflight missing syndicated_saved: %s", formatted)
	}

	editedJSON := `[
		{"uuid":"e1","path_edited":"/abs/edited.jpg","hidden":false},
		{"uuid":"e2","path_edited":null,"hidden":false},
		{"uuid":"e0","path_edited":"","hidden":true},
		{"uuid":"e_syn_unsaved","path_edited":null,"syndicated":true,"saved_to_library":false},
		{"uuid":"e_syn_saved","path_edited":null,"syndicated":true,"saved_to_library":true},
		{"uuid":"e_shared","path_edited":null,"shared":true,"albums":["Japan"]}
	]`
	ed, err := ParseEditedPhotos(editedJSON)
	if err != nil {
		t.Fatalf("ParseEditedPhotos: %v", err)
	}
	if ed.Total != 5 || ed.MissingPathEdited != 4 ||
		!reflect.DeepEqual(ed.UnrenderedUUIDs, []string{"e0", "e2", "e_shared", "e_syn_saved"}) ||
		!reflect.DeepEqual(ed.UnrenderedVisibleUUIDs, []string{"e2", "e_syn_saved"}) ||
		!reflect.DeepEqual(ed.UnrenderedHiddenUUIDs, []string{"e0"}) ||
		!reflect.DeepEqual(ed.UnrenderedShared, []SharedEditedAsset{{UUID: "e_shared", Albums: []string{"Japan"}}}) {
		t.Fatalf("edited = %+v", ed)
	}

	albumsJSON := `{
		"albums": {"Trips/Japan": 12, "Family": 5},
		"shared_albums": {"Japan": 10, "Friends": 4}
	}`
	alb, err := ParseAlbumsJSON(albumsJSON)
	if err != nil {
		t.Fatalf("ParseAlbumsJSON: %v", err)
	}
	if alb.RegularCount != 2 || alb.SharedCount != 2 {
		t.Fatalf("counts = %+v", alb)
	}
	if !reflect.DeepEqual(alb.SharedOverlapping, []string{"Japan"}) {
		t.Fatalf("SharedOverlapping = %v", alb.SharedOverlapping)
	}
	if !reflect.DeepEqual(alb.SharedNonOverlapping, []string{"Friends"}) {
		t.Fatalf("SharedNonOverlapping = %v", alb.SharedNonOverlapping)
	}
}

func TestParseServerInfo(t *testing.T) {
	raw := `Server Info (via user@example.com)
  Url: http://immich.internal:2283/api
  Version: 3.3.5
  Formats:
    Images: avif,bmp,jpg
    Videos: mov,mp4
  Statistics:
    Images: 15383
    Videos: 732
    Total: 16115
`
	info := ParseServerInfo(raw)
	want := ServerInfo{
		URL:     "http://immich.internal:2283/api",
		Version: "3.3.5",
		Images:  15383,
		Videos:  732,
		Total:   16115,
	}
	if info != want {
		t.Fatalf("info = %+v, want %+v", info, want)
	}
}

func TestGroupRawPairs(t *testing.T) {
	u1 := "11111111-1111-1111-1111-111111111111"
	u2 := "22222222-2222-2222-2222-222222222222"
	files := []string{
		"/tmp/" + u1 + ".JPG",
		"/tmp/" + u1 + ".NEF",
		"/tmp/" + u2 + ".HEIC", // unpaired
	}
	pathToAsset := map[string]string{
		files[0]: "asset-jpg-1",
		files[1]: "asset-raw-1",
		files[2]: "asset-heic-2",
	}
	pairs := GroupRawPairs(files, pathToAsset)
	want := []RawPair{{UUID: u1, JPGAssetID: "asset-jpg-1", RAWAssetID: "asset-raw-1"}}
	if !reflect.DeepEqual(pairs, want) {
		t.Fatalf("pairs = %+v, want %+v", pairs, want)
	}
}

type recordedCmd struct {
	name string
	args []string
}

type fakeRunner struct {
	cmds []recordedCmd
	fn   func(name string, args []string) (CmdResult, error)
}

func (f *fakeRunner) Run(_ context.Context, name string, args []string, _ []string) (CmdResult, error) {
	f.cmds = append(f.cmds, recordedCmd{name: name, args: append([]string(nil), args...)})
	return f.fn(name, args)
}

func TestExportInvariants(t *testing.T) {
	tmp := t.TempDir()
	libDir := filepath.Join(tmp, "Photos Library.photoslibrary")
	outDir := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		fn: func(name string, args []string) (CmdResult, error) {
			joined := strings.Join(args, " ")
			// Assert hardlink safety invariants on every export command.
			if slices.Contains(args, "export") {
				for _, forbidden := range []string{"--exiftool", "--touch-file", "--sidecar-drop-ext"} {
					if slices.Contains(args, forbidden) {
						t.Fatalf("forbidden flag %s passed to export: %v", forbidden, args)
					}
				}
				if slices.Contains(args, "--export-as-hardlink") && slices.Contains(args, "--download-missing") {
					t.Fatalf("must never combine --export-as-hardlink and --download-missing: %v", args)
				}
				// Create dummy staged files so dirHasFiles returns true.
				out := args[slices.Index(args, "export")+1]
				if slices.Contains(args, "--not-hidden") {
					_ = os.MkdirAll(filepath.Join(out, "__timeline__"), 0o755)
					_ = os.WriteFile(filepath.Join(out, "__timeline__", "IMG_1.HEIC"), []byte("a"), 0o644)
					_ = os.MkdirAll(filepath.Join(out, "Trip"), 0o755)
					_ = os.WriteFile(filepath.Join(out, "Trip", "IMG_2.HEIC"), []byte("b"), 0o644)
				} else if slices.Contains(args, "--hidden") {
					_ = os.WriteFile(filepath.Join(out, "HID_1.HEIC"), []byte("h"), 0o644)
				} else if slices.Contains(args, "--use-photokit") {
					if slices.Contains(args, "unrendered-hid") {
						if filepath.Base(out) != "hidden" {
							t.Fatalf("hidden unrendered edited photo leaked to %q: %v", out, args)
						}
						if slices.Contains(args, "--directory") {
							t.Fatalf("hidden unrendered edited export must not pass --directory: %v", args)
						}
						_ = os.WriteFile(filepath.Join(out, "HID_EDIT.HEIC"), []byte("he"), 0o644)
					}
					if slices.Contains(args, "unrendered-vis") {
						if filepath.Base(out) != "albums" {
							t.Fatalf("visible unrendered edited photo exported to wrong dir %q: %v", out, args)
						}
						if !slices.Contains(args, "--directory") {
							t.Fatalf("visible unrendered edited export must pass --directory: %v", args)
						}
						_ = os.WriteFile(filepath.Join(out, "__timeline__", "VIS_EDIT.HEIC"), []byte("ve"), 0o644)
					}
				}
				return CmdResult{}, nil
			}
			if strings.Contains(joined, "albums --json") {
				return CmdResult{Stdout: `{"albums":{"Trip":1},"shared_albums":{"Trip":1,"UniqueShared":2}}`}, nil
			}
			if strings.Contains(joined, "query --edited --json") {
				return CmdResult{Stdout: `[{"uuid":"unrendered-vis","path_edited":null,"hidden":false},{"uuid":"unrendered-hid","path_edited":null,"hidden":true}]`}, nil
			}
			return CmdResult{}, nil
		},
	}

	syncer := &Syncer{Runner: runner}
	report, err := syncer.Export(context.Background(), ExportOptions{
		CommonOptions: CommonOptions{
			Library:     libDir,
			PicturesDir: tmp,
			Offline:     true,
		},
		OutDir: outDir,
	})
	if err != nil {
		t.Fatalf("Export error: %v", err)
	}

	if !report.HasHidden || !report.HasTimeline || !report.HasAlbums {
		t.Fatalf("expected all 3 stages populated, got %+v", report)
	}
	if !reflect.DeepEqual(report.SharedAlbumsExported, []string{"UniqueShared"}) {
		t.Fatalf("SharedAlbumsExported = %v", report.SharedAlbumsExported)
	}
	if !reflect.DeepEqual(report.SharedAlbumsSkipped, []string{"Trip"}) {
		t.Fatalf("SharedAlbumsSkipped = %v", report.SharedAlbumsSkipped)
	}
	if !reflect.DeepEqual(report.RenderedEditedUUIDs, []string{"unrendered-hid", "unrendered-vis"}) {
		t.Fatalf("RenderedEditedUUIDs = %v", report.RenderedEditedUUIDs)
	}

	// Verify __timeline__ was moved out of albums/ to timeline/ and hidden rendered edit landed in hidden/.
	if _, err := os.Stat(filepath.Join(outDir, "albums", "__timeline__")); !os.IsNotExist(err) {
		t.Fatal("expected albums/__timeline__ to be moved to timeline/")
	}
	if _, err := os.Stat(filepath.Join(outDir, "timeline", "IMG_1.HEIC")); err != nil {
		t.Fatalf("expected timeline/IMG_1.HEIC: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "timeline", "VIS_EDIT.HEIC")); err != nil {
		t.Fatalf("expected timeline/VIS_EDIT.HEIC: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outDir, "hidden", "HID_EDIT.HEIC")); err != nil {
		t.Fatalf("expected hidden/HID_EDIT.HEIC: %v", err)
	}
}

func TestExportIdempotentReRun(t *testing.T) {
	tmp := t.TempDir()
	libDir := filepath.Join(tmp, "Photos Library.photoslibrary")
	outDir := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-populate timeline/ with existing files to simulate a re-run against an existing --out dir.
	existingTimeline := filepath.Join(outDir, "timeline")
	if err := os.MkdirAll(filepath.Join(existingTimeline, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingTimeline, "OLD.HEIC"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingTimeline, "IMG_1.HEIC"), []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existingTimeline, "sub", "KEEP.HEIC"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		fn: func(name string, args []string) (CmdResult, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "albums --json") {
				return CmdResult{Stdout: `{"albums":{},"shared_albums":{}}`}, nil
			}
			if strings.Contains(joined, "query --edited --json") {
				return CmdResult{Stdout: `[]`}, nil
			}
			if slices.Contains(args, "export") && slices.Contains(args, "--not-hidden") {
				out := args[slices.Index(args, "export")+1]
				_ = os.MkdirAll(filepath.Join(out, "__timeline__", "sub"), 0o755)
				_ = os.WriteFile(filepath.Join(out, "__timeline__", "IMG_1.HEIC"), []byte("fresh"), 0o644)
				_ = os.WriteFile(filepath.Join(out, "__timeline__", "NEW.HEIC"), []byte("new"), 0o644)
				_ = os.WriteFile(filepath.Join(out, "__timeline__", "sub", "SUBNEW.HEIC"), []byte("subnew"), 0o644)
			}
			return CmdResult{}, nil
		},
	}

	syncer := &Syncer{Runner: runner}
	report, err := syncer.Export(context.Background(), ExportOptions{
		CommonOptions: CommonOptions{Library: libDir, PicturesDir: tmp},
		OutDir:        outDir,
	})
	if err != nil {
		t.Fatalf("re-run Export error: %v", err)
	}
	if !report.HasTimeline {
		t.Fatalf("expected HasTimeline=true, got %+v", report)
	}
	if _, err := os.Stat(filepath.Join(outDir, "albums", "__timeline__")); !os.IsNotExist(err) {
		t.Fatal("expected albums/__timeline__ to be removed after merge")
	}
	data, err := os.ReadFile(filepath.Join(existingTimeline, "IMG_1.HEIC"))
	if err != nil || string(data) != "fresh" {
		t.Fatalf("IMG_1.HEIC = %q, err=%v; want fresh", string(data), err)
	}
	for _, rel := range []string{"OLD.HEIC", "NEW.HEIC", filepath.Join("sub", "KEEP.HEIC"), filepath.Join("sub", "SUBNEW.HEIC")} {
		if _, err := os.Stat(filepath.Join(existingTimeline, rel)); err != nil {
			t.Fatalf("expected %s to exist after merge: %v", rel, err)
		}
	}
}

func TestPostSyncFlagsStacksAndAlbumPrune(t *testing.T) {
	tmp := t.TempDir()
	libDir := filepath.Join(tmp, "Photos Library.photoslibrary")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}

	u1 := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	var (
		visibilityUpdates [][]string
		favoriteUpdates   [][]string
		stacksCreated     [][]string
		albumRemovals     map[string][]string
	)
	albumRemovals = make(map[string][]string)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/assets/bulk-upload-check":
			var req struct {
				Assets []BulkUploadCheckItem `json:"assets"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var results []BulkUploadCheckResult
			for _, a := range req.Assets {
				base := filepath.Base(a.ID)
				var assetID string
				switch {
				case strings.Contains(base, "hidden-edit"):
					assetID = "srv-hidden-edit-1"
				case strings.Contains(base, "hidden"):
					assetID = "srv-hidden-1"
				case strings.Contains(base, "fav-edit"):
					assetID = "srv-fav-edit-1"
				case strings.Contains(base, "fav"):
					assetID = "srv-fav-1"
				case strings.HasSuffix(base, ".JPG"):
					assetID = "srv-jpg-1"
				case strings.HasSuffix(base, ".NEF"):
					assetID = "srv-raw-1"
				}
				results = append(results, BulkUploadCheckResult{
					ID:      a.ID,
					Action:  "reject",
					AssetID: assetID,
					Reason:  "duplicate",
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})

		case r.Method == http.MethodPut && r.URL.Path == "/api/assets":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			var ids []string
			for _, v := range req["ids"].([]any) {
				ids = append(ids, v.(string))
			}
			if _, ok := req["visibility"]; ok {
				visibilityUpdates = append(visibilityUpdates, ids)
			}
			if _, ok := req["isFavorite"]; ok {
				favoriteUpdates = append(favoriteUpdates, ids)
			}
			w.WriteHeader(http.StatusNoContent)

		case r.Method == http.MethodGet && r.URL.Path == "/api/stacks":
			_ = json.NewEncoder(w).Encode([]StackInfo{})

		case r.Method == http.MethodPost && r.URL.Path == "/api/stacks":
			var req struct {
				AssetIDs []string `json:"assetIds"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			stacksCreated = append(stacksCreated, req.AssetIDs)
			w.WriteHeader(http.StatusCreated)

		case r.Method == http.MethodGet && r.URL.Path == "/api/albums":
			_ = json.NewEncoder(w).Encode([]AlbumSummaryAPI{
				{ID: "alb-1", AlbumName: "Safari"},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/albums/alb-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":        "alb-1",
				"albumName": "Safari",
				"assets": []map[string]string{
					{"id": "srv-jpg-1"},
					{"id": "srv-raw-1"},
				},
			})

		case r.Method == http.MethodDelete && r.URL.Path == "/api/albums/alb-1/assets":
			var req struct {
				IDs []string `json:"ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			albumRemovals["alb-1"] = append(albumRemovals["alb-1"], req.IDs...)
			w.WriteHeader(http.StatusOK)

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	authPath := filepath.Join(tmp, "auth.yml")
	if err := os.WriteFile(authPath, []byte("url: "+srv.URL+"/api\nkey: |-\n  test-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	runner := &fakeRunner{
		fn: func(name string, args []string) (CmdResult, error) {
			if slices.Contains(args, "query") {
				switch {
				case slices.Contains(args, "--hidden") && slices.Contains(args, "--edited"):
					return CmdResult{Stdout: `[{"uuid":"hid-edit-uuid","path_edited":null,"hidden":true}]`}, nil
				case slices.Contains(args, "--favorite") && slices.Contains(args, "--edited"):
					return CmdResult{Stdout: `[{"uuid":"fav-edit-uuid","path_edited":null,"favorite":true}]`}, nil
				}
				return CmdResult{Stdout: `[]`}, nil
			}
			out := args[slices.Index(args, "export")+1]
			switch {
			case slices.Contains(args, "--hidden"):
				_ = os.WriteFile(filepath.Join(out, "hidden.heic"), []byte("h"), 0o644)
			case slices.Contains(args, "--favorite"):
				_ = os.WriteFile(filepath.Join(out, "fav.heic"), []byte("f"), 0o644)
			case slices.Contains(args, "--use-photokit") && slices.Contains(args, "hid-edit-uuid"):
				if slices.Contains(args, "--export-as-hardlink") {
					t.Fatalf("PhotoKit edited export must not use --export-as-hardlink: %v", args)
				}
				_ = os.WriteFile(filepath.Join(out, "hidden-edit.heic"), []byte("he"), 0o644)
			case slices.Contains(args, "--use-photokit") && slices.Contains(args, "fav-edit-uuid"):
				if slices.Contains(args, "--export-as-hardlink") {
					t.Fatalf("PhotoKit edited export must not use --export-as-hardlink: %v", args)
				}
				_ = os.WriteFile(filepath.Join(out, "fav-edit.heic"), []byte("fe"), 0o644)
			case slices.Contains(args, "--has-raw"):
				_ = os.WriteFile(filepath.Join(out, u1+".JPG"), []byte("jpg"), 0o644)
				_ = os.WriteFile(filepath.Join(out, u1+".NEF"), []byte("raw"), 0o644)
			}
			return CmdResult{}, nil
		},
	}

	syncer := &Syncer{Runner: runner}
	report, err := syncer.PostSync(context.Background(), PostSyncOptions{
		CommonOptions: CommonOptions{
			Library:     libDir,
			PicturesDir: tmp,
			AuthPath:    authPath,
		},
	})
	if err != nil {
		t.Fatalf("PostSync error: %v", err)
	}

	if report.Hidden == nil || report.Hidden.UpdatedAssets != 2 {
		t.Fatalf("unexpected hidden report: %+v", report.Hidden)
	}
	if report.Favorites == nil || report.Favorites.UpdatedAssets != 2 {
		t.Fatalf("unexpected favorites report: %+v", report.Favorites)
	}
	if report.Stacks == nil || report.Stacks.StacksCreated != 1 || report.Stacks.AlbumRawPruned != 1 {
		t.Fatalf("unexpected stacks report: %+v", report.Stacks)
	}
	if !reflect.DeepEqual(visibilityUpdates, [][]string{{"srv-hidden-1", "srv-hidden-edit-1"}}) {
		t.Fatalf("visibilityUpdates = %v", visibilityUpdates)
	}
	if !reflect.DeepEqual(favoriteUpdates, [][]string{{"srv-fav-1", "srv-fav-edit-1"}}) {
		t.Fatalf("favoriteUpdates = %v", favoriteUpdates)
	}
	if !reflect.DeepEqual(stacksCreated, [][]string{{"srv-jpg-1", "srv-raw-1"}}) {
		t.Fatalf("stacksCreated = %v (JPEG must be primaryAssetId)", stacksCreated)
	}
	if !reflect.DeepEqual(albumRemovals["alb-1"], []string{"srv-raw-1"}) {
		t.Fatalf("albumRemovals = %v", albumRemovals)
	}
}

func TestDownloadUsesPhotoKitAndCleansTempDir(t *testing.T) {
	tmp := t.TempDir()
	queryCalls := 0
	var sawNotSyndicatedPass, sawSyndicatedSavedPass bool
	runner := &fakeRunner{
		fn: func(name string, args []string) (CmdResult, error) {
			if slices.Contains(args, "query") && slices.Contains(args, "--missing") {
				queryCalls++
				if queryCalls == 1 {
					return CmdResult{Stdout: `[
						{"uuid":"p1","shared":false,"syndicated":false,"saved_to_library":false},
						{"uuid":"s1","shared":true,"syndicated":false,"saved_to_library":false},
						{"uuid":"syn-saved-1","shared":false,"syndicated":true,"saved_to_library":true},
						{"uuid":"syn-unsaved-1","shared":false,"syndicated":true,"saved_to_library":false}
					]`}, nil
				}
				return CmdResult{Stdout: `[
					{"uuid":"syn-unsaved-1","shared":false,"syndicated":true,"saved_to_library":false}
				]`}, nil
			}
			if slices.Contains(args, "export") {
				if !slices.Contains(args, "--use-photokit") {
					t.Fatalf("download must always pass --use-photokit: %v", args)
				}
				if slices.Contains(args, "--export-as-hardlink") {
					t.Fatalf("download must never pass --export-as-hardlink: %v", args)
				}
				if slices.Contains(args, "--not-syndicated") {
					sawNotSyndicatedPass = true
				}
				if slices.Contains(args, "--uuid") && slices.Contains(args, "syn-saved-1") {
					sawSyndicatedSavedPass = true
				}
			}
			return CmdResult{}, nil
		},
	}

	syncer := &Syncer{Runner: runner}
	report, err := syncer.Download(context.Background(), CommonOptions{PicturesDir: tmp})
	if err != nil {
		t.Fatalf("Download error: %v", err)
	}
	if report.BeforeMissing != 3 || report.AfterMissing != 0 || report.Downloaded != 3 {
		t.Fatalf("unexpected download report: %+v", report)
	}
	if !sawNotSyndicatedPass || !sawSyndicatedSavedPass {
		t.Fatalf("expected both download passes, got notSyndicated=%v syndicatedSaved=%v", sawNotSyndicatedPass, sawSyndicatedSavedPass)
	}
	entries, _ := os.ReadDir(tmp)
	if len(entries) != 0 {
		t.Fatalf("expected temp download dir cleaned, found: %v", entries)
	}
}

func TestRunTriggersDownloadForSyndicatedSavedOnly(t *testing.T) {
	tmp := t.TempDir()
	libDir := filepath.Join(tmp, "Photos Library.photoslibrary")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(tmp, "auth.yml")
	if err := os.WriteFile(authPath, []byte("url: http://127.0.0.1:2283/api\nkey: k\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	missingCalls := 0
	var downloadedSavedUUID bool
	runner := &fakeRunner{
		fn: func(name string, args []string) (CmdResult, error) {
			joined := strings.Join(args, " ")
			switch {
			case slices.Contains(args, "server-info"):
				return CmdResult{Stdout: "Url: http://127.0.0.1:2283/api\nVersion: 3.3.5\nTotal: 10\n"}, nil
			case strings.Contains(joined, "query --missing --json"):
				missingCalls++
				if missingCalls <= 2 {
					return CmdResult{Stdout: `[{"uuid":"syn-saved-only","shared":false,"syndicated":true,"saved_to_library":true}]`}, nil
				}
				return CmdResult{Stdout: `[]`}, nil
			case strings.Contains(joined, "query --edited --json"):
				return CmdResult{Stdout: `[]`}, nil
			case strings.Contains(joined, "albums --json"):
				return CmdResult{Stdout: `{"albums":{},"shared_albums":{}}`}, nil
			case slices.Contains(args, "--count"):
				return CmdResult{Stdout: "0\n"}, nil
			case slices.Contains(args, "export") && slices.Contains(args, "--download-missing"):
				if slices.Contains(args, "--not-syndicated") {
					t.Fatalf("unexpected --not-syndicated pass when only syndicated_saved is missing: %v", args)
				}
				if slices.Contains(args, "--uuid") && slices.Contains(args, "syn-saved-only") {
					downloadedSavedUUID = true
				}
			}
			return CmdResult{}, nil
		},
	}

	syncer := &Syncer{Runner: runner}
	report, err := syncer.Run(context.Background(), RunOptions{
		CommonOptions: CommonOptions{
			Library:     libDir,
			PicturesDir: tmp,
			AuthPath:    authPath,
		},
		SkipPostSync: true,
	})
	if err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if report.Download == nil || report.Download.BeforeMissing != 1 || report.Download.Downloaded != 1 {
		t.Fatalf("expected Download to run for syndicated_saved asset, got %+v", report.Download)
	}
	if !downloadedSavedUUID {
		t.Fatal("expected PhotoKit --uuid download for syn-saved-only")
	}
}

func TestExportSkipsUnsavedSyndicatedAndOverlappingSharedEditedAssets(t *testing.T) {
	tmp := t.TempDir()
	libDir := filepath.Join(tmp, "Photos Library.photoslibrary")
	outDir := filepath.Join(tmp, "staging")
	if err := os.MkdirAll(libDir, 0o755); err != nil {
		t.Fatal(err)
	}

	var exportedAllowedShared bool
	runner := &fakeRunner{
		fn: func(name string, args []string) (CmdResult, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "albums --json") {
				return CmdResult{Stdout: `{"albums":{"Trip":3},"shared_albums":{"Trip":2,"Friends":1}}`}, nil
			}
			if strings.Contains(joined, "query --edited --json") {
				return CmdResult{Stdout: `[
					{"uuid":"u-syn-unsaved","path_edited":null,"syndicated":true,"saved_to_library":false},
					{"uuid":"u-shared-overlap","path_edited":null,"shared":true,"albums":["Trip"]},
					{"uuid":"u-shared-ok","path_edited":null,"shared":true,"albums":["Friends","Trip"]},
					{"uuid":"u-personal","path_edited":null,"shared":false,"hidden":false}
				]`}, nil
			}
			if slices.Contains(args, "export") && slices.Contains(args, "--use-photokit") {
				if slices.Contains(args, "u-syn-unsaved") {
					t.Fatalf("unsaved syndicated edited asset must never be exported via --uuid: %v", args)
				}
				if slices.Contains(args, "u-shared-overlap") {
					t.Fatalf("overlapping Shared Album edited asset must never be exported via --uuid: %v", args)
				}
				out := args[slices.Index(args, "export")+1]
				if slices.Contains(args, "u-shared-ok") {
					if filepath.Base(out) != "Friends" {
						t.Fatalf("expected non-overlapping shared edit exported strictly into Friends, got %q: %v", out, args)
					}
					exportedAllowedShared = true
					_ = os.WriteFile(filepath.Join(out, "SHARED_EDIT.JPG"), []byte("se"), 0o644)
				}
			}
			return CmdResult{}, nil
		},
	}

	syncer := &Syncer{Runner: runner}
	rep, err := syncer.Export(context.Background(), ExportOptions{
		CommonOptions: CommonOptions{Library: libDir, PicturesDir: tmp},
		OutDir:        outDir,
	})
	if err != nil {
		t.Fatalf("Export error: %v", err)
	}
	if !exportedAllowedShared {
		t.Fatal("expected non-overlapping shared edited asset to be exported into albums/Friends")
	}
	if !reflect.DeepEqual(rep.RenderedEditedUUIDs, []string{"u-personal", "u-shared-ok"}) {
		t.Fatalf("RenderedEditedUUIDs = %v, want [u-personal u-shared-ok]", rep.RenderedEditedUUIDs)
	}
	if _, err := os.Stat(filepath.Join(outDir, "albums", "Trip")); !os.IsNotExist(err) {
		t.Fatal("overlapping Shared Album 'Trip' must not be created by unrendered edit pass")
	}
}

func TestRunExportFailureCleansOrDisclosesStagingDir(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run("keep_staging="+strings.ToLower(map[bool]string{true: "true", false: "false"}[keep]), func(t *testing.T) {
			tmp := t.TempDir()
			libDir := filepath.Join(tmp, "Photos Library.photoslibrary")
			if err := os.MkdirAll(libDir, 0o755); err != nil {
				t.Fatal(err)
			}
			authPath := filepath.Join(tmp, "auth.yml")
			if err := os.WriteFile(authPath, []byte("url: http://127.0.0.1:2283/api\nkey: k\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			runner := &fakeRunner{
				fn: func(name string, args []string) (CmdResult, error) {
					joined := strings.Join(args, " ")
					switch {
					case slices.Contains(args, "server-info"):
						return CmdResult{Stdout: "Url: http://127.0.0.1:2283/api\nVersion: 3.3.5\nTotal: 1\n"}, nil
					case strings.Contains(joined, "query --missing --json"), strings.Contains(joined, "query --edited --json"):
						return CmdResult{Stdout: `[]`}, nil
					case strings.Contains(joined, "albums --json"):
						return CmdResult{Stdout: `{"albums":{},"shared_albums":{}}`}, nil
					case slices.Contains(args, "--count"):
						return CmdResult{Stdout: "0\n"}, nil
					case slices.Contains(args, "export"):
						return CmdResult{ExitCode: 1, Stderr: "disk error"}, os.ErrPermission
					}
					return CmdResult{}, nil
				},
			}

			syncer := &Syncer{Runner: runner}
			rep, err := syncer.Run(context.Background(), RunOptions{
				CommonOptions: CommonOptions{Library: libDir, PicturesDir: tmp, AuthPath: authPath},
				KeepStaging:   keep,
			})
			if err == nil || rep.StagingDir == "" || !strings.Contains(err.Error(), rep.StagingDir) {
				t.Fatalf("expected error disclosing staging dir %q, got err=%v", rep.StagingDir, err)
			}
			_, statErr := os.Stat(rep.StagingDir)
			if keep {
				if statErr != nil || !strings.Contains(err.Error(), "staging preserved at") {
					t.Fatalf("expected staging preserved with KeepStaging=true, statErr=%v err=%v", statErr, err)
				}
			} else {
				if !os.IsNotExist(statErr) || !rep.StagingCleaned || !strings.Contains(err.Error(), "staging cleaned at") {
					t.Fatalf("expected staging cleaned with KeepStaging=false, statErr=%v cleaned=%v err=%v", statErr, rep.StagingCleaned, err)
				}
			}
		})
	}
}
