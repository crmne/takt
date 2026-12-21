package container

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"takt.now/takt/internal/model"
)

// ImageHash names the image built from c in repoRoot: 16 hex digits of a
// hash of the Dockerfile, its lockfiles and COPY sources, target and build
// args. A worker tags the image it builds with it and pushes it to the
// coordinator's registry as <repo>:<hash>-<arch>. The client works it out
// when it submits a job too, so the registry keeps that tag while the job
// waits or runs. It is "" when c isn't built from a Dockerfile.
func ImageHash(repoRoot string, c *model.Container) string {
	if c == nil || c.Dockerfile == "" {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "dockerfile=%s\ncontext=%s\ntarget=%s\n", c.Dockerfile, c.Context, c.Target)
	keys := make([]string, 0, len(c.BuildArgs))
	for k := range c.BuildArgs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(h, "arg %s=%s\n", k, c.BuildArgs[k])
	}
	for _, id := range slices.Sorted(maps.Keys(c.BuildSecrets)) {
		fmt.Fprintf(h, "secret %s=%s\n", id, c.BuildSecrets[id])
	}
	for _, rel := range HashInputs(repoRoot, c) {
		data, _ := os.ReadFile(filepath.Join(repoRoot, rel))
		fmt.Fprintf(h, "file %s %d\n", rel, len(data))
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// CacheKey names the image built from c's Dockerfile, context and target
// across changes to its other inputs: a worker building a new version takes
// the layers that didn't change from the last one pushed under this key. It
// is "" when c isn't built from a Dockerfile.
func CacheKey(c *model.Container) string {
	if c == nil || c.Dockerfile == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("dockerfile=%s\ncontext=%s\ntarget=%s\n", c.Dockerfile, c.Context, c.Target)))
	return hex.EncodeToString(sum[:])[:12]
}
