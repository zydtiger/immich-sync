package immichsync

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DefaultAuthPath returns ~/.config/immich/auth.yml (respecting XDG_CONFIG_HOME).
func DefaultAuthPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "immich", "auth.yml")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "immich", "auth.yml")
}

// DefaultPicturesDir returns ~/Pictures.
func DefaultPicturesDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Pictures")
}

// DefaultLibraryPath returns ~/Pictures/Photos Library.photoslibrary.
func DefaultLibraryPath() string {
	return filepath.Join(DefaultPicturesDir(), "Photos Library.photoslibrary")
}

// LoadAuthConfig parses an Immich CLI auth.yml file.
// Supports both single-line values and YAML block scalars (such as `key: |-`).
func LoadAuthConfig(path string) (AuthConfig, error) {
	if strings.TrimSpace(path) == "" {
		path = DefaultAuthPath()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return AuthConfig{}, fmt.Errorf("read auth config %s: %w", path, err)
	}
	cfg, err := ParseAuthYAML(string(data))
	if err != nil {
		return AuthConfig{}, fmt.Errorf("parse auth config %s: %w", path, err)
	}
	return cfg, nil
}

// ParseAuthYAML extracts url and key from Immich's auth.yml without external YAML dependencies.
func ParseAuthYAML(content string) (AuthConfig, error) {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var cfg AuthConfig

	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Only handle top-level key: value pairs.
		if raw[0] == ' ' || raw[0] == '\t' {
			continue
		}
		colon := strings.IndexByte(raw, ':')
		if colon < 0 {
			continue
		}
		k := strings.TrimSpace(raw[:colon])
		v := strings.TrimSpace(raw[colon+1:])

		var resolved string
		if isBlockScalar(v) {
			var blockLines []string
			baseIndent := -1
			for i+1 < len(lines) {
				next := lines[i+1]
				if strings.TrimSpace(next) == "" {
					if baseIndent >= 0 {
						blockLines = append(blockLines, "")
					}
					i++
					continue
				}
				indent := leadingSpaces(next)
				if indent == 0 {
					break
				}
				if baseIndent < 0 {
					baseIndent = indent
				}
				if indent < baseIndent {
					break
				}
				blockLines = append(blockLines, next[baseIndent:])
				i++
			}
			resolved = strings.TrimSpace(strings.Join(blockLines, "\n"))
		} else {
			resolved = unquoteYAML(v)
		}

		switch k {
		case "url":
			cfg.URL = strings.TrimRight(resolved, "/")
		case "key":
			cfg.Key = resolved
		}
	}

	if cfg.URL == "" {
		return AuthConfig{}, fmt.Errorf("missing 'url' field")
	}
	if cfg.Key == "" {
		return AuthConfig{}, fmt.Errorf("missing 'key' field")
	}
	return cfg, nil
}

func isBlockScalar(v string) bool {
	return v == "|" || v == "|-" || v == "|+" || v == ">" || v == ">-" || v == ">+"
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func unquoteYAML(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return v[1 : len(v)-1]
		}
	}
	return v
}
