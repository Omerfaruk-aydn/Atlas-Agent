package tools

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// navigableURL accepts http(s) URLs as they are and turns a file:// URL or
// an absolute local path into a file URL, so a local HTML page opens
// without a throwaway web server. A local target must be an existing file
// inside root, the project, so the browser reads no more than view would.
func navigableURL(raw, root string) (string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw, nil
	}
	path := raw
	if strings.HasPrefix(strings.ToLower(raw), "file://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("invalid file URL: %w", err)
		}
		path = u.Path
		if u.Host != "" && u.Host != "localhost" {
			// file://C:/x parses the drive as the host.
			path = u.Host + u.Path
		}
		// file:///D:/x arrives as /D:/x; drop the slash before a drive.
		if len(path) > 2 && path[0] == '/' && path[2] == ':' {
			path = path[1:]
		}
	} else if !filepath.IsAbs(raw) {
		return "", fmt.Errorf("url must be http(s), file://, or an absolute path to a local file")
	}
	path = filepath.Clean(filepath.FromSlash(path))
	if !insideRoot(root, path) {
		return "", fmt.Errorf("local pages open only from the project folder (%s); serve other files over http", root)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("local file not found: %s", path)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory; name the HTML file", path)
	}
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return (&url.URL{Scheme: "file", Path: slashed}).String(), nil
}

func insideRoot(root, path string) bool {
	if root == "" {
		return false
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(abs, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
