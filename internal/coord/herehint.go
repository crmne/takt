package coord

import (
	"path/filepath"
	"regexp"
	"strings"

	"takt.now/takt/internal/config"
	"takt.now/takt/internal/container"
	"takt.now/takt/internal/gitship"
	"takt.now/takt/internal/model"
)

// HereHintText is what Takt says about a --here test or build that could
// run anywhere.
const HereHintText = "hint: this looks like a test or build and nothing in it needs this machine, and the project has an image: leave out --here so it runs in that image wherever there is room. Keep --here only for something running here (a dev server, the local database, a device)."

// testOrBuild matches the commands of common test and build tools.
var testOrBuild = regexp.MustCompile(`(^|[\s;&|('"])(` +
	`cargo\s+(test|build|nextest|clippy|check|bench)\b|` +
	`go\s+(test|build|vet)\b|` +
	`(npm|pnpm|yarn|bun)\s+(run\s+)?(test|build|ci)\b|` +
	`(python3?\s+-m\s+)?(pytest|tox|nox)\b|` +
	`(bundle\s+exec\s+)?(rspec|rails\s+test|rake\s+(test|spec))\b|` +
	`(\./)?(bin|script)/(ci|test|check|build|rspec|rails\s+test)\b|` +
	`make(\s|$)|ninja\b|cmake\s+--build|ctest\b|` +
	`(\./)?gradlew?\s+\S*(build|test|check)|mvn\s+\S*(test|package|verify|install)|` +
	`xcodebuild\b|swift\s+(build|test)\b|dotnet\s+(build|test)\b|mix\s+test\b|zig\s+build\b|` +
	`(npx\s+)?(jest|vitest)\b)`)

// quotedWord is a word in quotes that needs none.
var quotedWord = regexp.MustCompile(`'([\w@%+=:,./-]+)'`)

// plainWords is command without the quotes its simple words don't need, to
// match it: takt run quotes every word it is given ('go' 'test' './...').
func plainWords(command string) string { return quotedWord.ReplaceAllString(command, "$1") }

// HereHint is HereHintText when j, a --here job someone asked for, looks
// like a test or build that could run anywhere: its command is a test or
// build tool's, it names no path outside its checkout, no local service
// and no feature, and its project has an image to run it in. "" otherwise.
// It costs nothing but a pattern match for any other command.
func HereHint(j model.Job) string {
	if !j.Here || j.WorkDir == "" || len(j.Needs.Features) > 0 || !testOrBuild.MatchString(plainWords(j.Command)) {
		return ""
	}
	root, err := gitship.RepoRoot(j.WorkDir)
	if err != nil || root == "" {
		return ""
	}
	if needsThisMachine(j.Command, j.Env, root, j.WorkDir) {
		return ""
	}
	cfg, _, _ := config.FindAndLoad(j.WorkDir)
	image, dockerfile := "", ""
	if cfg != nil {
		image, dockerfile = cfg.Image, cfg.Dockerfile
	}
	if spec, err := container.Detect(root, image, dockerfile); err != nil || spec == nil {
		return ""
	}
	return HereHintText
}

// systemDirs hold the tools a command runs, the same in every image.
var systemDirs = []string{"/usr/", "/bin/", "/sbin/", "/dev/", "/proc/", "/etc/", "/opt/", "/nix/"}

// needsThisMachine says whether a command or its env names something only
// this machine has: a path outside the checkout at root (a scratchpad
// script, another worktree, a home directory), a variable that may be one,
// or a local service.
func needsThisMachine(command string, env []string, root, workDir string) bool {
	words := strings.FieldsFunc(command+" "+strings.Join(env, " "), func(r rune) bool {
		return strings.ContainsRune(" \t\n;&|()'\"`=,<>", r)
	})
	for _, w := range words {
		lower := strings.ToLower(w)
		switch {
		case strings.Contains(lower, "localhost"), strings.Contains(lower, "127.0.0.1"), strings.Contains(lower, "[::1]"):
			return true
		case strings.HasPrefix(w, "~"), strings.HasPrefix(w, "$"), strings.Contains(w, "${"):
			return true
		case filepath.IsAbs(w):
			if !inside(root, w) && !systemPath(w) {
				return true
			}
		case strings.HasPrefix(w, "../"):
			if !inside(root, filepath.Join(workDir, w)) {
				return true
			}
		}
	}
	return false
}

func inside(root, p string) bool {
	rel, err := filepath.Rel(root, filepath.Clean(p))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func systemPath(p string) bool {
	for _, d := range systemDirs {
		if strings.HasPrefix(p+"/", d) {
			return true
		}
	}
	return false
}
