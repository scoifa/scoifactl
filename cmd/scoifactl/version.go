package main

import (
	"runtime"
	"runtime/debug"
)

const releaseVersion = "0.3.0-dev"

var releaseRevision string

type version struct {
	Version      string `json:"version"`
	Revision     string `json:"revision,omitempty"`
	Modified     bool   `json:"modified,omitempty"`
	GoVersion    string `json:"goVersion"`
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
}

func currentVersion() version {
	result := version{
		Version: releaseVersion, Revision: releaseRevision, GoVersion: runtime.Version(),
		OS: runtime.GOOS, Architecture: runtime.GOARCH,
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				if result.Revision == "" {
					result.Revision = setting.Value
				}
			case "vcs.modified":
				result.Modified = setting.Value == "true"
			}
		}
	}
	return result
}
