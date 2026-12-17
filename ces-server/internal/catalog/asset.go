package catalog

import (
	"regexp"
	"strings"
)

var assetTripleRE = regexp.MustCompile(`(?i)(?:(?:aarch64|arm64|armv8|x86_64|amd64|x64)[-_](?:apple-darwin|darwin|unknown-linux-musl|unknown-linux-gnu|linux-musl|linux-gnu|linux|pc-windows-msvc|windows-msvc|windows)|(?:darwin|macos|linux|windows)[-_](?:aarch64|arm64|armv8|x86_64|amd64|x64))`)

// AssetTemplate replaces the version and platform triple in an asset filename
// with stable placeholders used to remember an admin's platform preference.
func AssetTemplate(name, version string) string {
	out := name
	if version != "" {
		out = strings.ReplaceAll(out, "v"+version, "$VERSION")
		out = strings.ReplaceAll(out, version, "$VERSION")
	}
	return assetTripleRE.ReplaceAllString(out, "$$TRIPLE")
}
