package immichsync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ImmichClient performs direct REST API calls against an Immich server.
// It explicitly disables HTTP proxy env vars so LAN requests to a local Immich server never fail.
type ImmichClient struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewImmichClient creates a direct-transport Immich API client.
func NewImmichClient(cfg AuthConfig) *ImmichClient {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &ImmichClient{
		baseURL: strings.TrimRight(cfg.URL, "/"),
		apiKey:  cfg.Key,
		http: &http.Client{
			Transport: transport,
			Timeout:   60 * time.Second,
		},
	}
}

// BulkUploadCheckItem is one entry in POST /assets/bulk-upload-check.
type BulkUploadCheckItem struct {
	ID       string `json:"id"`
	Checksum string `json:"checksum"`
}

// BulkUploadCheckResult is one result from POST /assets/bulk-upload-check.
type BulkUploadCheckResult struct {
	ID      string `json:"id"`
	Action  string `json:"action"`
	AssetID string `json:"assetId,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// BulkUploadCheck resolves local file SHA-1 checksums to server asset IDs.
func (c *ImmichClient) BulkUploadCheck(ctx context.Context, items []BulkUploadCheckItem) ([]BulkUploadCheckResult, error) {
	if len(items) == 0 {
		return nil, nil
	}
	const chunkSize = 2000
	var all []BulkUploadCheckResult
	for i := 0; i < len(items); i += chunkSize {
		end := min(i+chunkSize, len(items))
		reqBody := struct {
			Assets []BulkUploadCheckItem `json:"assets"`
		}{Assets: items[i:end]}
		var resp struct {
			Results []BulkUploadCheckResult `json:"results"`
		}
		if err := c.doJSON(ctx, http.MethodPost, "/assets/bulk-upload-check", reqBody, &resp); err != nil {
			return nil, fmt.Errorf("bulk-upload-check: %w", err)
		}
		all = append(all, resp.Results...)
	}
	return all, nil
}

// UpdateAssetsVisibility sets visibility (e.g. "hidden") on the given asset IDs.
func (c *ImmichClient) UpdateAssetsVisibility(ctx context.Context, ids []string, visibility string) error {
	if len(ids) == 0 {
		return nil
	}
	const chunkSize = 500
	for i := 0; i < len(ids); i += chunkSize {
		end := min(i+chunkSize, len(ids))
		reqBody := struct {
			IDs        []string `json:"ids"`
			Visibility string   `json:"visibility"`
		}{IDs: ids[i:end], Visibility: visibility}
		if err := c.doJSON(ctx, http.MethodPut, "/assets", reqBody, nil); err != nil {
			return fmt.Errorf("update visibility=%s: %w", visibility, err)
		}
	}
	return nil
}

// UpdateAssetsFavorite sets isFavorite on the given asset IDs.
func (c *ImmichClient) UpdateAssetsFavorite(ctx context.Context, ids []string, favorite bool) error {
	if len(ids) == 0 {
		return nil
	}
	const chunkSize = 500
	for i := 0; i < len(ids); i += chunkSize {
		end := min(i+chunkSize, len(ids))
		reqBody := struct {
			IDs        []string `json:"ids"`
			IsFavorite bool     `json:"isFavorite"`
		}{IDs: ids[i:end], IsFavorite: favorite}
		if err := c.doJSON(ctx, http.MethodPut, "/assets", reqBody, nil); err != nil {
			return fmt.Errorf("update isFavorite=%v: %w", favorite, err)
		}
	}
	return nil
}

// StackInfo represents an existing Immich stack returned by GET /stacks.
type StackInfo struct {
	ID             string `json:"id"`
	PrimaryAssetID string `json:"primaryAssetId"`
	Assets         []struct {
		ID string `json:"id"`
	} `json:"assets"`
}

// ListStacks fetches all existing stacks on the server.
func (c *ImmichClient) ListStacks(ctx context.Context) ([]StackInfo, error) {
	var stacks []StackInfo
	if err := c.doJSON(ctx, http.MethodGet, "/stacks", nil, &stacks); err != nil {
		return nil, fmt.Errorf("list stacks: %w", err)
	}
	return stacks, nil
}

// CreateStack creates an asset stack; assetIds[0] becomes the primary cover asset.
func (c *ImmichClient) CreateStack(ctx context.Context, assetIDs []string) error {
	reqBody := struct {
		AssetIDs []string `json:"assetIds"`
	}{AssetIDs: assetIDs}
	if err := c.doJSON(ctx, http.MethodPost, "/stacks", reqBody, nil); err != nil {
		return fmt.Errorf("create stack %v: %w", assetIDs, err)
	}
	return nil
}

// AlbumSummaryAPI represents an album returned by GET /albums.
type AlbumSummaryAPI struct {
	ID        string `json:"id"`
	AlbumName string `json:"albumName"`
}

// AlbumDetailAPI represents an album returned by GET /albums/<id>.
type AlbumDetailAPI struct {
	ID        string `json:"id"`
	AlbumName string `json:"albumName"`
	Assets    []struct {
		ID string `json:"id"`
	} `json:"assets"`
}

// ListAlbums fetches all albums.
func (c *ImmichClient) ListAlbums(ctx context.Context) ([]AlbumSummaryAPI, error) {
	var albums []AlbumSummaryAPI
	if err := c.doJSON(ctx, http.MethodGet, "/albums", nil, &albums); err != nil {
		return nil, fmt.Errorf("list albums: %w", err)
	}
	return albums, nil
}

// GetAlbum fetches one album including its asset IDs.
func (c *ImmichClient) GetAlbum(ctx context.Context, albumID string) (AlbumDetailAPI, error) {
	var album AlbumDetailAPI
	if err := c.doJSON(ctx, http.MethodGet, "/albums/"+albumID, nil, &album); err != nil {
		return AlbumDetailAPI{}, fmt.Errorf("get album %s: %w", albumID, err)
	}
	return album, nil
}

// RemoveAssetsFromAlbum removes the given asset IDs from an album.
func (c *ImmichClient) RemoveAssetsFromAlbum(ctx context.Context, albumID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	const chunkSize = 500
	for i := 0; i < len(ids); i += chunkSize {
		end := min(i+chunkSize, len(ids))
		reqBody := struct {
			IDs []string `json:"ids"`
		}{IDs: ids[i:end]}
		if err := c.doJSON(ctx, http.MethodDelete, "/albums/"+albumID+"/assets", reqBody, nil); err != nil {
			return fmt.Errorf("remove assets from album %s: %w", albumID, err)
		}
	}
	return nil
}

func (c *ImmichClient) doJSON(ctx context.Context, method, path string, reqBody any, respOut any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		b, err := json.Marshal(reqBody)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300] + "..."
		}
		return fmt.Errorf("HTTP %d %s %s: %s", resp.StatusCode, method, path, msg)
	}
	if respOut != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, respOut); err != nil {
			return fmt.Errorf("decode %s %s response: %w", method, path, err)
		}
	}
	return nil
}
