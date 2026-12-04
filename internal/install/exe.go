// exe.go holds StableExe.

package install

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// cellarLinks returns the Homebrew links that stay across an upgrade for a
// binary at <prefix>/Cellar/<formula>/<version>/<rest>. It returns nothing
// for a path outside a Cellar.
func cellarLinks(real string) []string {
	sep := string(filepath.Separator)
	parts := strings.Split(real, sep)
	i := slices.Index(parts, "Cellar")
	if i < 0 || len(parts) < i+4 {
		return nil
	}
	prefix := strings.Join(parts[:i], sep)
	rest := filepath.Join(parts[i+3:]...)
	return []string{
		filepath.Join(prefix, rest),
		filepath.Join(prefix, "opt", parts[i+1], rest),
	}
}

// StableExe returns the path of the running binary that install records. exe
// is os.Executable and invoked is os.Args[0]. A Homebrew Cellar path names
// one version, so install records the link that leads to it.
func StableExe(exe, invoked string) (string, error) {
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	links := cellarLinks(real)
	if links == nil {
		return real, nil
	}
	if !strings.ContainsRune(invoked, filepath.Separator) {
		invoked, _ = exec.LookPath(invoked)
	}
	for _, c := range append([]string{invoked, exe}, links...) {
		if c == "" {
			continue
		}
		if c, err = filepath.Abs(c); err != nil || cellarLinks(c) != nil {
			continue
		}
		if target, err := filepath.EvalSymlinks(c); err == nil && target == real {
			return c, nil
		}
	}
	return real, nil
}
