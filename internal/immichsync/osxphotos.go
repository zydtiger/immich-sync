package immichsync

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// osxPhoto is the subset of fields returned by `osxphotos query --json`.
type osxPhoto struct {
	UUID           string   `json:"uuid"`
	Shared         bool     `json:"shared"`
	Syndicated     bool     `json:"syndicated"`
	SavedToLibrary bool     `json:"saved_to_library"`
	Hidden         bool     `json:"hidden"`
	Favorite       bool     `json:"favorite"`
	HasRaw         bool     `json:"has_raw"`
	PathEdited     *string  `json:"path_edited"`
	Albums         []string `json:"albums"`
}

// osxAlbumsJSON is the schema returned by `osxphotos albums --json`.
type osxAlbumsJSON struct {
	Albums       map[string]int `json:"albums"`
	SharedAlbums map[string]int `json:"shared_albums"`
}

func (o CommonOptions) osxphotosCmd(subArgs ...string) (string, []string) {
	var args []string
	if o.OSXPhotosBin != "" {
		args = append(args, subArgs...)
		if o.Library != "" {
			args = append(args, "--library", o.Library)
		}
		return o.OSXPhotosBin, args
	}
	if o.Offline {
		args = append(args, "--offline")
	}
	args = append(args, "osxphotos")
	args = append(args, subArgs...)
	if o.Library != "" {
		args = append(args, "--library", o.Library)
	}
	return "uvx", args
}

func (o CommonOptions) immichBin() string {
	if o.ImmichBin != "" {
		return o.ImmichBin
	}
	return "immich"
}

func (o CommonOptions) resolvedLibrary() string {
	if strings.TrimSpace(o.Library) != "" {
		return o.Library
	}
	return DefaultLibraryPath()
}

func (o CommonOptions) resolvedPicturesDir() string {
	if strings.TrimSpace(o.PicturesDir) != "" {
		return o.PicturesDir
	}
	return DefaultPicturesDir()
}

func (o CommonOptions) resolvedAuthPath() string {
	if strings.TrimSpace(o.AuthPath) != "" {
		return o.AuthPath
	}
	return DefaultAuthPath()
}

// ParseMissingPhotos classifies `osxphotos query --missing --json` output.
func ParseMissingPhotos(rawJSON string) (MissingSummary, error) {
	var photos []osxPhoto
	if err := json.Unmarshal([]byte(rawJSON), &photos); err != nil {
		return MissingSummary{}, fmt.Errorf("parse osxphotos missing json: %w", err)
	}
	s := MissingSummary{Total: len(photos)}
	for _, p := range photos {
		if p.Shared {
			s.Shared++
		} else if p.Syndicated {
			if p.SavedToLibrary {
				s.SyndicatedSaved++
				if p.UUID != "" {
					s.SyndicatedSavedUUIDs = append(s.SyndicatedSavedUUIDs, p.UUID)
				}
			} else {
				s.SyndicatedUnsaved++
			}
		} else {
			s.Personal++
		}
	}
	sort.Strings(s.SyndicatedSavedUUIDs)
	return s, nil
}

// ParseEditedPhotos inspects `osxphotos query --edited --json` output for unrendered derivatives.
// Unsaved Messages ("Shared with You") syndicated previews are excluded, and Shared Album assets
// are separated from personal visible/hidden library assets so overlapping Shared Albums stay isolated.
func ParseEditedPhotos(rawJSON string) (EditedSummary, error) {
	var photos []osxPhoto
	if err := json.Unmarshal([]byte(rawJSON), &photos); err != nil {
		return EditedSummary{}, fmt.Errorf("parse osxphotos edited json: %w", err)
	}
	var s EditedSummary
	for _, p := range photos {
		if p.Syndicated && !p.SavedToLibrary {
			continue
		}
		s.Total++
		if p.PathEdited == nil || strings.TrimSpace(*p.PathEdited) == "" {
			s.MissingPathEdited++
			if p.UUID != "" {
				s.UnrenderedUUIDs = append(s.UnrenderedUUIDs, p.UUID)
				switch {
				case p.Shared:
					albums := append([]string(nil), p.Albums...)
					sort.Strings(albums)
					s.UnrenderedShared = append(s.UnrenderedShared, SharedEditedAsset{
						UUID:   p.UUID,
						Albums: albums,
					})
				case p.Hidden:
					s.UnrenderedHiddenUUIDs = append(s.UnrenderedHiddenUUIDs, p.UUID)
				default:
					s.UnrenderedVisibleUUIDs = append(s.UnrenderedVisibleUUIDs, p.UUID)
				}
			}
		}
	}
	sort.Strings(s.UnrenderedUUIDs)
	sort.Strings(s.UnrenderedVisibleUUIDs)
	sort.Strings(s.UnrenderedHiddenUUIDs)
	sort.Slice(s.UnrenderedShared, func(i, j int) bool {
		return s.UnrenderedShared[i].UUID < s.UnrenderedShared[j].UUID
	})
	return s, nil
}

// ParseAlbumsJSON classifies regular vs shared albums and detects leaf name collisions.
func ParseAlbumsJSON(rawJSON string) (AlbumSummary, error) {
	var parsed osxAlbumsJSON
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return AlbumSummary{}, fmt.Errorf("parse osxphotos albums json: %w", err)
	}
	s := AlbumSummary{
		RegularCount: len(parsed.Albums),
		SharedCount:  len(parsed.SharedAlbums),
	}
	regularLeafs := make(map[string]struct{}, len(parsed.Albums))
	for name := range parsed.Albums {
		regularLeafs[leafAlbumName(name)] = struct{}{}
	}
	for name := range parsed.SharedAlbums {
		if _, exists := regularLeafs[leafAlbumName(name)]; exists {
			s.SharedOverlapping = append(s.SharedOverlapping, name)
		} else {
			s.SharedNonOverlapping = append(s.SharedNonOverlapping, name)
		}
	}
	sort.Strings(s.SharedNonOverlapping)
	sort.Strings(s.SharedOverlapping)
	return s, nil
}

func leafAlbumName(name string) string {
	if idx := strings.LastIndexByte(name, '/'); idx >= 0 {
		return name[idx+1:]
	}
	return name
}

// ParseServerInfo parses human-readable output of `immich server-info`.
func ParseServerInfo(output string) ServerInfo {
	var info ServerInfo
	for _, line := range strings.Split(output, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Url:"):
			info.URL = strings.TrimSpace(strings.TrimPrefix(trimmed, "Url:"))
		case strings.HasPrefix(trimmed, "Version:"):
			info.Version = strings.TrimSpace(strings.TrimPrefix(trimmed, "Version:"))
		case strings.HasPrefix(trimmed, "Images:"):
			// Skip the Formats "Images: avif,bmp,..." line; Statistics line is an integer.
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Images:"))
			if n, err := strconv.Atoi(val); err == nil {
				info.Images = n
			}
		case strings.HasPrefix(trimmed, "Videos:"):
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Videos:"))
			if n, err := strconv.Atoi(val); err == nil {
				info.Videos = n
			}
		case strings.HasPrefix(trimmed, "Total:"):
			val := strings.TrimSpace(strings.TrimPrefix(trimmed, "Total:"))
			if n, err := strconv.Atoi(val); err == nil {
				info.Total = n
			}
		}
	}
	return info
}

func queryCount(ctx context.Context, runner CommandRunner, opts CommonOptions, queryArgs ...string) (int, error) {
	args := append([]string{"query"}, queryArgs...)
	args = append(args, "--count")
	bin, fullArgs := opts.osxphotosCmd(args...)
	res, err := runner.Run(ctx, bin, fullArgs, nil)
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(res.Stdout)
	if len(fields) == 0 {
		return 0, fmt.Errorf("empty count output for osxphotos %s", strings.Join(args, " "))
	}
	n, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return 0, fmt.Errorf("parse count %q: %w", res.Stdout, err)
	}
	return n, nil
}
