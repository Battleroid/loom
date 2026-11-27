// Package version holds the release version. The release workflow sets it at link time through the
// Dockerfile's VERSION build arg; local builds report "dev".
package version

// Version is the semver release (without the leading v), or "dev".
var Version = "dev"
