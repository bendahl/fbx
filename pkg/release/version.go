package release

import (
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
)

func CLIVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	return formatVersion(info)
}

// ManagerVersion reads the installed file even when the service is stopped.
func ManagerVersion() string {
	return binaryVersion(managerPath)
}

func binaryVersion(path string) string {
	info, err := buildinfo.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "not installed"
	}
	if err != nil {
		return "unknown"
	}
	return formatVersion(info)
}

// Go records untagged commits as pseudo-versions ending in a timestamp and revision.
var pseudoVersion = regexp.MustCompile(`[.-][0-9]{14}-[a-f0-9]{12}$`)

func formatVersion(info *debug.BuildInfo) string {
	var revision string
	var dirty bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "-tags":
			if version := stampedVersion(setting.Value); version != "" {
				return version
			}
		case "vcs.modified":
			dirty = setting.Value == "true"
		case "vcs.revision":
			revision = setting.Value
		}
	}
	tag, _, _ := strings.Cut(info.Main.Version, "+")
	if tag == "(devel)" || pseudoVersion.MatchString(tag) {
		tag = ""
	}
	if revision == "" {
		revision = "unknown"
	}
	if tag == "" {
		return "(dev) " + revision
	}
	if dirty {
		return "(dev) " + tag
	}
	return tag + " " + revision
}

// build.sh records the version as a build tag so it can also be read
// from a stopped manager's executable without running it.
func stampedVersion(tags string) string {
	for _, tag := range strings.Split(tags, ",") {
		stamp, ok := strings.CutPrefix(tag, "fbx_version_")
		if !ok {
			continue
		}
		data, err := hex.DecodeString(stamp)
		if err == nil && !strings.ContainsAny(string(data), "\r\n") {
			return string(data)
		}
	}
	return ""
}
