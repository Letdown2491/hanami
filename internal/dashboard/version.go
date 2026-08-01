package dashboard

import "runtime/debug"

// appVersion is hanami's release version. Bump it on a release.
const appVersion = "0.14.0"

// buildRevision returns the short VCS commit the binary was built from, or "" if
// the build carries no VCS stamp (e.g. built outside a git tree, as in some
// container builds). Go embeds this automatically when building within the repo.
func buildRevision() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" {
			if len(s.Value) > 7 {
				return s.Value[:7]
			}
			return s.Value
		}
	}
	return ""
}
