package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const initUsage = `Usage: ela init --from SOURCE [--revision FULL_SHA]
Run in the target directory. SOURCE must be a trusted local Git worktree
root. Use its committed HEAD or a full lowercase commit ID.
Creates elastica/ and PROJECT.md without overwriting either. Leaves docs/
unchanged and prints one prompt for the next step; does not run AI.
Help: ela init -h | --help`

var initSHA = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

func runInit(args []string, stdout, stderr io.Writer) int {
	if isHelp(args) {
		return writeHelp(stdout, stderr, initUsage)
	}
	if (len(args) != 2 && len(args) != 4) || args[0] != "--from" || args[1] == "" || strings.HasPrefix(args[1], "-") ||
		(len(args) == 4 && (args[2] != "--revision" || !initSHA.MatchString(args[3]))) {
		fmt.Fprintln(stderr, initUsage)
		return 2
	}
	revision := ""
	if len(args) == 4 {
		revision = args[3]
	}
	if err := initialize(args[1], revision, stdout); err != nil {
		return fail(stderr, err)
	}
	return 0
}

// Read committed objects, never the source checkout, the caller's Git
// context, replacement objects, or missing objects from a promisor remote.
func initGit(source string, args ...string) ([]byte, error) {
	flags := []string{"--no-optional-locks", "--no-replace-objects", "--no-lazy-fetch", "-c", "core.fsmonitor=false"}
	cmd := exec.Command("git", append(flags, args...)...)
	cmd.Dir = source
	for _, env := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(env), "GIT_") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0")
	return cmd.Output()
}

func readInitSource(source, revision string) (map[string][]byte, error) {
	dotgit, err := os.Lstat(source + string(os.PathSeparator) + ".git")
	if err != nil || (!dotgit.IsDir() && !dotgit.Mode().IsRegular()) {
		return nil, problem("INIT_SOURCE", Location{}, "expected a local Git worktree root")
	}
	root, err := initGit(source, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	if err != nil || string(root) != "true\n\n" {
		return nil, problem("INIT_SOURCE", Location{}, "cannot verify Git worktree root; check Git support for --no-lazy-fetch")
	}
	if revision == "" {
		head, err := initGit(source, "rev-parse", "--verify", "HEAD")
		revision = strings.TrimSpace(string(head))
		if err != nil || !initSHA.MatchString(revision) {
			return nil, problem("INIT_SOURCE", Location{}, "cannot resolve HEAD")
		}
	}
	// Check the exact object type, not a tag peeled to a commit or an
	// abbreviated SHA-256 object supplied as a 40-character SHA-1.
	resolved, resolveErr := initGit(source, "rev-parse", "--verify", revision+"^{commit}")
	if resolveErr != nil || strings.TrimSpace(string(resolved)) != revision {
		return nil, problem("INIT_SOURCE", Location{}, "expected a full commit ID available locally")
	}
	tree, err := initGit(source, append([]string{"ls-tree", "-lz", revision, "--"}, initSourcePaths...)...)
	if err != nil {
		return nil, problem("INIT_SOURCE", Location{}, "cannot read committed rules")
	}
	files := make(map[string][]byte)
	for _, row := range strings.Split(strings.TrimSuffix(string(tree), "\x00"), "\x00") {
		meta, name, ok := strings.Cut(row, "\t")
		fields := strings.Fields(meta)
		if !ok || !slices.Contains(initSourcePaths, name) || len(fields) != 4 || (fields[0] != "100644" && fields[0] != "100755") || fields[1] != "blob" || !initSHA.MatchString(fields[2]) {
			return nil, problem("INIT_SOURCE", Location{}, "expected regular files for the development rules")
		}
		size, err := strconv.Atoi(fields[3])
		if err != nil || size <= 0 || size > 2<<20 {
			return nil, problem("INIT_SOURCE", Location{}, "invalid rule file size")
		}
		data, err := initGit(source, "cat-file", "blob", fields[2])
		if err != nil || len(data) != size || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || len(bytes.TrimSpace(data)) == 0 {
			return nil, problem("INIT_SOURCE", Location{}, "expected nonempty UTF-8 rule text")
		}
		files[name] = data
	}
	for _, name := range initSourcePaths {
		if files[name] == nil {
			return nil, problem("INIT_SOURCE", Location{name, 0}, "missing committed rule")
		}
	}
	project, err := buildInitProject(revision, files)
	if err != nil {
		return nil, problem("INIT_SOURCE", Location{}, "cannot prepare PROJECT.md from the development rules")
	}
	files["PROJECT.md"] = project
	return files, nil
}

// Both names must be absent before any write. Exclusive creation also
// rejects an intervening collision. Never recursively delete a directory:
// on failure only remove our own entries, in reverse creation order.
func initialize(source, revision string, stdout io.Writer) (err error) {
	root, err := os.OpenRoot(".")
	if err != nil {
		return errors.New("cannot open the target directory")
	}
	defer root.Close()
	for _, name := range []string{"elastica", "PROJECT.md"} {
		if _, err := root.Lstat(name); err == nil {
			return problem("INIT_CONFLICT", Location{name, 0}, "destination already exists")
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("cannot inspect %s", name)
		}
	}
	files, err := readInitSource(source, revision)
	if err != nil {
		return err
	}

	var created []string
	defer func() {
		if err == nil {
			return
		}
		incomplete := false
		for i := len(created) - 1; i >= 0; i-- {
			if removeErr := root.Remove(created[i]); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
				incomplete = true
			}
		}
		if incomplete {
			err = fmt.Errorf("%w; cleanup incomplete, inspect elastica/ and PROJECT.md", err)
		}
	}()
	dirs := map[string]bool{".": true}
	for _, name := range append(slices.Clone(initSourcePaths), "PROJECT.md") {
		// Create each parent exclusively, starting with elastica itself.
		var parents []string
		for dir := path.Dir(name); !dirs[dir]; dir = path.Dir(dir) {
			parents = append(parents, dir)
		}
		for _, dir := range slices.Backward(parents) {
			if err := root.Mkdir(dir, 0755); err != nil {
				return fmt.Errorf("cannot create %s", dir)
			}
			created = append(created, dir)
			dirs[dir] = true
		}
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return fmt.Errorf("cannot create %s", name)
		}
		created = append(created, name)
		_, writeErr := f.Write(files[name])
		closeErr := f.Close()
		if writeErr != nil || closeErr != nil {
			return fmt.Errorf("cannot write %s", name)
		}
	}
	_, err = fmt.Fprintln(stdout, initPrompt)
	return err
}
