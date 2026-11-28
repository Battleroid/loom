// Package version holds the build's release version and commit. The release
// workflow sets both at link time through the Dockerfile's VERSION and COMMIT
// build args; local builds report "dev" and "unknown".
package version

// Version is the semver release (without the leading v), or "dev".
var Version = "dev"

// Commit is the git commit the binary was built from (short sha), or "unknown".
var Commit = "unknown"

// Short is the commit trimmed to 7 characters.
func Short() string {
	if len(Commit) > 7 {
		return Commit[:7]
	}
	return Commit
}

// String is "0.1.2 (abc1234)", or "dev (abc1234)" for local builds.
func String() string {
	return Version + " (" + Short() + ")"
}
