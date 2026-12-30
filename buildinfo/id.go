package buildinfo

import "runtime/debug"

// ID is this binary's build id, as it says it to the holder and the brokers: the
// version, then the VCS revision when the build recorded one
// ("+dirty" for a modified tree: setup's stamped Tree, which
// ignores untracked files, else Go's vcs.modified).
func ID() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return Version
	}
	return buildID(Version, Tree, bi.Settings)
}

func buildID(version, tree string, settings []debug.BuildSetting) string {
	id := version
	rev, dirty := "", false
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if tree != "" { // setup's stamp, git's tracked view: untracked files never count
		dirty = tree == "dirty"
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if rev != "" {
		id += "+" + rev
	}
	if dirty {
		id += "+dirty"
	}
	return id
}
