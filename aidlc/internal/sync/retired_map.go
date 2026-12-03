package sync

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/shubhangtiwari/aidlc/aidlc/internal/contract"
)

const RetiredMapCleanupKey = "retired_repo_map_cleanup"

type RetiredMapDecision struct {
	Path     string
	Reason   string
	checksum string
}

func (d RetiredMapDecision) RemovesFile() bool { return d.checksum != "" }

// PlanRetiredMapCleanup applies only when updating an initialized repository to a
// scaffold that ships the Make helpers without the retired payload.
func PlanRetiredMapCleanup(targetDir string, previous *contract.TargetManifest, plan Plan) ([]RetiredMapDecision, error) {
	if previous == nil || previous.Metadata[RetiredMapCleanupKey] == "1" {
		return nil, nil
	}
	if helper, ok := plan.Files[".ai/Makefile.inc"]; !ok || strings.Contains(string(helper.Content), "ai-map:") {
		return nil, nil
	}
	for name := range plan.Files {
		if name == ".ai/repo-map-protocol.md" || strings.HasPrefix(name, "docs/map/") {
			return nil, nil
		}
	}

	locked := map[string]string{}
	for _, file := range previous.Files {
		switch file.Path {
		case ".ai/repo-map-protocol.md", "docs/map/.gitignore":
			locked[file.Path] = file.Checksum
		}
	}

	names := make([]string, 0, len(retiredMapChecksums))
	for name := range retiredMapChecksums {
		names = append(names, name)
	}
	sort.Strings(names)
	root, err := os.OpenRoot(targetDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	var decisions []RetiredMapDecision
	for _, name := range names {
		parent := path.Dir(name)
		if err := checkCleanupParents(root, parent); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if errors.Is(err, errUnsafeCleanupPath) {
				if len(decisions) == 0 || decisions[len(decisions)-1].Path != parent {
					decisions = append(decisions, RetiredMapDecision{Path: parent, Reason: "directory must be reviewed manually"})
				}
				continue
			}
			return nil, err
		}
		var checksum string
		var err error
		if len(retiredMapChecksums[name]) > 0 || locked[name] != "" {
			checksum, _, err = cleanupChecksum(root, name)
		} else {
			_, err = root.Lstat(name)
		}
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case errors.Is(err, errUnsafeCleanupPath):
			decisions = append(decisions, RetiredMapDecision{Path: name, Reason: "path is not a stable regular file"})
		case err != nil:
			return nil, err
		case locked[name] != "" && locked[name] != checksum:
			decisions = append(decisions, RetiredMapDecision{Path: name, Reason: "contents differ from the previous lock"})
		case checksum != "" && (locked[name] == checksum || slices.Contains(retiredMapChecksums[name], checksum)):
			decisions = append(decisions, RetiredMapDecision{Path: name, Reason: "matches the retired AIDLC file checksum", checksum: checksum})
		default:
			decisions = append(decisions, RetiredMapDecision{Path: name, Reason: "original contents could not be verified"})
		}
	}
	return decisions, nil
}

// ApplyRetiredMapCleanup rechecks planned removals so changes made after planning
// are preserved. Missing files are safe to skip when retrying a partial update.
func ApplyRetiredMapCleanup(targetDir string, decisions []RetiredMapDecision) ([]RetiredMapDecision, []string, error) {
	if len(decisions) == 0 {
		return nil, nil, nil
	}
	root, err := os.OpenRoot(targetDir)
	if err != nil {
		return decisions, nil, err
	}
	defer root.Close()

	var removed []string
	for i, decision := range decisions {
		if !decision.RemovesFile() {
			continue
		}
		name := decision.Path
		err := checkCleanupParents(root, path.Dir(name))
		if err == nil {
			err = removeMatchingCleanupFile(root, name, decision.checksum)
		}
		switch {
		case err == nil:
			removed = append(removed, name)
		case errors.Is(err, fs.ErrNotExist):
		case errors.Is(err, errUnsafeCleanupPath):
			decisions[i] = RetiredMapDecision{Path: name, Reason: "path changed after planning"}
		default:
			return decisions, removed, fmt.Errorf("remove retired file %s: %w", name, err)
		}
	}
	return decisions, removed, nil
}

var errUnsafeCleanupPath = errors.New("unsafe retired file path")

func checkCleanupParents(root *os.Root, dir string) error {
	var name string
	for _, part := range strings.Split(dir, "/") {
		name = path.Join(name, part)
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errUnsafeCleanupPath
		}
	}
	return nil
}

func cleanupChecksum(root *os.Root, name string) (string, fs.FileInfo, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errUnsafeCleanupPath
	}
	file, err := root.Open(name)
	if err != nil {
		return "", nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return "", nil, errUnsafeCleanupPath
	}
	checksum, err := readerChecksum(file)
	return checksum, opened, err
}

func removeMatchingCleanupFile(root *os.Root, name, want string) error {
	checksum, checked, err := cleanupChecksum(root, name)
	if err != nil {
		return err
	}
	current, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if checksum != want || !os.SameFile(checked, current) || !current.Mode().IsRegular() ||
		checked.Size() != current.Size() || !checked.ModTime().Equal(current.ModTime()) {
		return errUnsafeCleanupPath
	}
	return root.Remove(name)
}
