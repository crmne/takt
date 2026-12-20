// Package desktop installs Herdr's local extension without changing layouts.
package desktop

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed mods/takt/main.js mods/takt/mod.json mods/takt/mark-*.svg mods/takt/icon-*.svg
var Files embed.FS

func appHome(home string) string {
	if base := os.Getenv("HERDR_APP_HOME"); base != "" {
		return base
	}
	return filepath.Join(home, ".config", "herdr-app")
}

// Ensure follows Herdr's local profile, including when a user installs
// Herdr after Takt. An explicit uninstall survives upgrades.
func Ensure(home string) error {
	base := appHome(home)
	if !filepath.IsAbs(base) {
		return fmt.Errorf("need an absolute config folder")
	}
	if fi, err := os.Stat(base); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if !fi.IsDir() {
		return fmt.Errorf("not a folder: %s", base)
	}
	if _, err := os.Stat(filepath.Join(base, ".takt-panel-disabled")); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_, err := configure(base, true)
	return err
}

func Configure(home string, install bool) (string, error) {
	base := appHome(home)
	if !filepath.IsAbs(base) {
		return "", fmt.Errorf("need an absolute config folder")
	}
	path, err := configure(base, install)
	if err != nil {
		return "", err
	}
	const disabled = ".takt-panel-disabled"
	if install {
		if err := os.Remove(filepath.Join(base, disabled)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	} else if _, err := os.Stat(base); err == nil {
		if err := writeAtomic(base, disabled, []byte("Run takt panel install desktop to enable.\n")); err != nil {
			return "", err
		}
	}
	return path, nil
}

func configure(base string, install bool) (string, error) {
	path := filepath.Join(base, "mods", "takt")
	bundle, err := fs.Sub(Files, "mods/takt")
	if err != nil {
		return "", err
	}
	return path, SyncBundle(path, bundle, install, nil)
}

// The receipt lists each file this installer wrote with its SHA-256, after
// a version line. Refuse an upgrade or removal if a user edited one of them
// or already has a mod by this name. Earlier releases wrote one digest
// over the bundle's files instead: that receipt is still read, and the next
// upgrade replaces it.
const (
	receipt       = ".takt-installed"
	receiptHeader = "takt receipt 2\n"
)

// prior is what the receipt at a mod's folder says.
type prior struct {
	listed  []string          // files the receipt names
	sums    map[string]string // their SHA-256 when installed
	found   bool              // there is a receipt
	earlier bool              // in the one-digest format of earlier releases
}

// owned checks the folder at path against its receipt and the bundle. A file
// that already has the bundle's content counts as Takt's too, so an upgrade
// that stopped halfway can run again. Without a receipt that also adopts a
// folder holding exactly the bundle's files; a file swapped for a folder, or
// the other way round, is refused.
func owned(path string, src []string, want map[string]string) (prior, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return prior{}, nil
	}
	if err != nil {
		return prior{}, err
	}
	if !info.IsDir() {
		return prior{}, fmt.Errorf("not a folder: %s", path)
	}
	// The bundle's folders must be real ones before the receipt check reads
	// files in them, and so must the receipt's.
	if err := realFolders(path, src); err != nil {
		return prior{}, err
	}
	// Herdr writes editor support files into each mod. Only the bundle's files
	// and the receipt's count, so an uninstalled mod can be installed again.
	p, err := readReceipt(path, src)
	if err != nil {
		return prior{}, err
	}
	if err := realFolders(path, p.listed); err != nil {
		return prior{}, err
	}
	for _, name := range append(p.listed, src...) {
		info, err := os.Lstat(filepath.Join(path, filepath.FromSlash(name)))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return prior{}, fmt.Errorf("leaving existing files at %s untouched", path)
		}
		sum, err := fileSum(os.DirFS(path), name)
		if err != nil {
			return prior{}, err
		}
		if sum != p.sums[name] && sum != want[name] {
			if p.found {
				return prior{}, fmt.Errorf("leaving edited files at %s untouched", path)
			}
			return prior{}, fmt.Errorf("leaving existing files at %s untouched", path)
		}
	}
	return p, nil
}

// realFolders refuses a link or file where one of the names has a folder,
// so no file is read or written elsewhere.
func realFolders(path string, names []string) error {
	for _, name := range names {
		for dir := filepath.Dir(filepath.FromSlash(name)); dir != "."; dir = filepath.Dir(dir) {
			info, err := os.Lstat(filepath.Join(path, dir))
			if err == nil && !info.IsDir() || err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("leaving existing files at %s untouched", path)
			}
		}
	}
	return nil
}

func readReceipt(path string, src []string) (prior, error) {
	marker := filepath.Join(path, receipt)
	fi, err := os.Lstat(marker)
	if errors.Is(err, os.ErrNotExist) {
		return prior{}, nil
	}
	unexpected := fmt.Errorf("unexpected installer receipt at %s", path)
	if err != nil || !fi.Mode().IsRegular() {
		return prior{}, unexpected
	}
	b, err := os.ReadFile(marker)
	if err != nil {
		return prior{}, err
	}
	p := prior{sums: map[string]string{}, found: true}
	if text, ok := bytes.CutPrefix(b, []byte(receiptHeader)); ok {
		for _, line := range strings.Split(strings.TrimSuffix(string(text), "\n"), "\n") {
			if line == "" {
				continue
			}
			sum, name, ok := strings.Cut(line, "  ")
			// Slash paths that stay inside the folder, on Windows too.
			if !ok || len(sum) != 64 || !fs.ValidPath(name) || strings.Contains(name, `\`) || !filepath.IsLocal(filepath.FromSlash(name)) {
				return prior{}, unexpected
			}
			p.sums[name] = sum
			p.listed = append(p.listed, name)
		}
		return p, nil
	}
	// A later version's receipt is not a digest from an earlier one.
	if bytes.HasPrefix(b, []byte("takt receipt ")) {
		return prior{}, unexpected
	}
	// An earlier receipt: one digest over the bundle's files that are there.
	// A file the bundle has and the folder lacks is one a newer Takt adds.
	// A file it had and this bundle dropped makes the digest differ, so that
	// folder is refused as edited; no released bundle has dropped a file.
	p.earlier = true
	for _, name := range src {
		if _, err := os.Lstat(filepath.Join(path, filepath.FromSlash(name))); err == nil {
			p.listed = append(p.listed, name)
		}
	}
	digest, err := digestFiles(os.DirFS(path), p.listed)
	if err != nil || !bytes.Equal(b, digest) {
		return prior{}, fmt.Errorf("leaving edited files at %s untouched", path)
	}
	for _, name := range p.listed {
		if p.sums[name], err = fileSum(os.DirFS(path), name); err != nil {
			return prior{}, err
		}
	}
	return p, nil
}

// bundleFiles lists a bundle's files, including those in folders, by
// slash-separated path. A flat bundle lists them as fs.ReadDir does.
func bundleFiles(bundle fs.FS) ([]string, error) {
	var names []string
	err := fs.WalkDir(bundle, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, name)
		}
		return err
	})
	return names, err
}

func SyncBundle(path string, bundle fs.FS, install bool, unlink func() error) error {
	src, err := bundleFiles(bundle)
	if err != nil {
		return err
	}
	want, err := sums(bundle, src)
	if err != nil {
		return err
	}
	p, err := owned(path, src, want)
	if err != nil {
		return err
	}
	if !install {
		if unlink != nil {
			if err := unlink(); err != nil {
				return err
			}
		}
		if !p.found {
			return nil
		}
		return removeBundle(path, append(p.listed, src...))
	}
	next := receiptFor(src, want)
	if p.found {
		if got, err := os.ReadFile(filepath.Join(path, receipt)); err == nil && bytes.Equal(got, next) {
			return nil
		}
	}
	// An earlier digest stops matching once some files are new, so an
	// upgrade that stops halfway could not run again: describe the folder
	// as it is now first.
	if p.earlier {
		if err := writeAtomic(path, receipt, receiptFor(p.listed, p.sums)); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	err = writeBundle(path, bundle, src)
	if err != nil && !p.found {
		// A first copy that stops halfway leaves only files this call wrote:
		// take them back, so the next install or removal finds no strangers.
		if cleanup := removeBundle(path, src); cleanup != nil {
			return errors.Join(err, cleanup)
		}
	}
	if err != nil {
		return err
	}
	// Files an earlier version installed and this one dropped go. They were
	// checked above: none of them is edited.
	var dropped []string
	for _, name := range p.listed {
		if !slices.Contains(src, name) {
			dropped = append(dropped, name)
		}
	}
	if err := removeFiles(path, dropped); err != nil {
		return err
	}
	// The receipt comes last: until then the old one still describes the folder.
	return writeAtomic(path, receipt, next)
}

func writeBundle(path string, bundle fs.FS, src []string) error {
	for _, name := range src {
		b, err := fs.ReadFile(bundle, name)
		if err != nil {
			return err
		}
		dir := filepath.Join(path, filepath.Dir(filepath.FromSlash(name)))
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		if err := writeAtomic(dir, filepath.Base(name), b); err != nil {
			return err
		}
	}
	return nil
}

// removeBundle removes the named files, then their folders and path while
// nothing else is in them. Files of the user's stay.
func removeBundle(path string, names []string) error {
	if err := removeFiles(path, names); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(path, receipt)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if rest, err := os.ReadDir(path); err != nil || len(rest) != 0 {
		return err
	}
	return os.Remove(path)
}

// removeFiles removes the named files and the folders they leave empty.
func removeFiles(path string, names []string) error {
	for _, name := range names {
		if err := os.Remove(filepath.Join(path, filepath.FromSlash(name))); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	// Deepest first, so a folder is empty once its subfolders are gone.
	for i := len(names) - 1; i >= 0; i-- {
		for dir := filepath.Dir(filepath.FromSlash(names[i])); dir != "."; dir = filepath.Dir(dir) {
			if rest, err := os.ReadDir(filepath.Join(path, dir)); err == nil && len(rest) == 0 {
				if err := os.Remove(filepath.Join(path, dir)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func fileSum(fsys fs.FS, name string) (string, error) {
	b, err := fs.ReadFile(fsys, name)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func sums(fsys fs.FS, names []string) (map[string]string, error) {
	out := map[string]string{}
	for _, name := range names {
		sum, err := fileSum(fsys, name)
		if err != nil {
			return nil, err
		}
		out[name] = sum
	}
	return out, nil
}

// receiptFor is the receipt for a bundle: the version line, then a
// "sum  path" line per file.
func receiptFor(src []string, sums map[string]string) []byte {
	b := []byte(receiptHeader)
	for _, name := range src {
		b = fmt.Appendf(b, "%s  %s\n", sums[name], name)
	}
	return b
}

// digestFiles is the receipt earlier releases wrote: one digest over the
// files' names and sums.
func digestFiles(fsys fs.FS, names []string) ([]byte, error) {
	h := sha256.New()
	for _, name := range names {
		b, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(h, "%s %x\n", name, sha256.Sum256(b))
	}
	return []byte(fmt.Sprintf("%x\n", h.Sum(nil))), nil
}

func writeAtomic(dir, name string, b []byte) error {
	f, err := os.CreateTemp(dir, ".takt-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
