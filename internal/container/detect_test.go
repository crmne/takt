package container

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"takt.now/takt/internal/model"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectNothingMeansHost(t *testing.T) {
	c, err := Detect(t.TempDir(), "", "")
	if err != nil || c != nil {
		t.Fatalf("want nil, got %+v %v", c, err)
	}
}

func TestDetectRootDockerfile(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Dockerfile", "FROM alpine\n")
	c, err := Detect(root, "", "")
	if err != nil || c == nil || c.Dockerfile != "Dockerfile" || c.Context != "." {
		t.Fatalf("got %+v %v", c, err)
	}
}

func TestTaktTomlWins(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Dockerfile", "FROM alpine\n")
	write(t, root, "ci/Dockerfile", "FROM alpine\n")
	if c, _ := Detect(root, "ruby:3.4", ""); c.Image != "ruby:3.4" {
		t.Fatalf("image line ignored: %+v", c)
	}
	if c, _ := Detect(root, "", "ci/Dockerfile"); c.Dockerfile != "ci/Dockerfile" {
		t.Fatalf("dockerfile line ignored: %+v", c)
	}
	if _, err := Detect(root, "", "../evil/Dockerfile"); err == nil {
		t.Fatal("path outside repo accepted")
	}
}

func TestDevcontainerBuildWinsOverRootDockerfile(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Dockerfile", "FROM alpine AS base\nFROM base AS ci\n")
	write(t, root, ".devcontainer/devcontainer.json", `{
  // comments and trailing commas are allowed
  "build": { "dockerfile": "../Dockerfile", "context": "..", "target": "ci", "args": {"A": "1"}, },
  "containerEnv": {"RAILS_ENV": "test"},
  "hostRequirements": {"gpu": "optional"},
}`)
	c, err := Detect(root, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.Dockerfile != "Dockerfile" || c.Context != "." || c.Target != "ci" || c.BuildArgs["A"] != "1" || c.Env["RAILS_ENV"] != "test" {
		t.Fatalf("got %+v", c)
	}
	if c.GPU {
		t.Fatal("optional gpu should not require one")
	}
}

func TestDevcontainerCompose(t *testing.T) {
	root := t.TempDir()
	write(t, root, ".devcontainer/devcontainer.json", `{"dockerComposeFile": ["compose.yaml"], "service": "app", "runServices": ["db"]}`)
	c, err := Detect(root, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(c.Compose, []string{".devcontainer/compose.yaml"}) || c.Service != "app" || !reflect.DeepEqual(c.RunServices, []string{"db"}) {
		t.Fatalf("got %+v", c)
	}
}

func TestHashInputsFollowCopies(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Dockerfile", "FROM ruby\nCOPY Gemfile Gemfile.lock ./\nCOPY vendor/x.gem \\\n  /tmp/\nCOPY --from=base /a /b\nCOPY . .\n")
	write(t, root, "Gemfile", "")
	write(t, root, "Gemfile.lock", "")
	write(t, root, "vendor/x.gem", "")
	write(t, root, "package.json", "{}")
	got := HashInputs(root, &model.Container{Dockerfile: "Dockerfile", Context: "."})
	want := []string{"Dockerfile", "Gemfile", "Gemfile.lock", "package.json", "vendor/x.gem"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// A new lockfile is a new image but the same cache: the next build takes
// the layers before the lockfile's COPY from the last one.
func TestCacheKeyOutlivesALockfileChange(t *testing.T) {
	root := t.TempDir()
	write(t, root, "Dockerfile", "FROM ruby\nCOPY Gemfile.lock ./\n")
	write(t, root, "Gemfile.lock", "rails (8.0)")
	c := &model.Container{Dockerfile: "Dockerfile", Context: "."}
	hash, key := ImageHash(root, c), CacheKey(c)
	write(t, root, "Gemfile.lock", "rails (8.1)")
	if ImageHash(root, c) == hash || CacheKey(c) != key {
		t.Fatal("a lockfile change must change the image's hash and keep its cache key")
	}
	if CacheKey(&model.Container{Dockerfile: "Dockerfile", Context: ".", Target: "test"}) == key {
		t.Fatal("another target shares the cache key")
	}
	if CacheKey(&model.Container{Image: "ruby"}) != "" {
		t.Fatal("an image that isn't built has a cache key")
	}
}

// A job detected on Windows recorded .devcontainer\Dockerfile, which Docker
// in the Linux VM couldn't open: every path a container carries uses
// forward slashes, whichever machine detected it.
func TestContainerPathsUseForwardSlashes(t *testing.T) {
	c := &model.Container{Source: `.devcontainer\devcontainer.json`, Dockerfile: `.devcontainer\Dockerfile`, Context: `.devcontainer\..`, Compose: []string{`.devcontainer\compose.yml`}}
	slashPaths(c)
	if c.Source != ".devcontainer/devcontainer.json" || c.Dockerfile != ".devcontainer/Dockerfile" || c.Context != ".devcontainer/.." || c.Compose[0] != ".devcontainer/compose.yml" {
		t.Fatalf("paths %+v", c)
	}
}
