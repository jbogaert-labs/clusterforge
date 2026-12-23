package monagent

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var digitsRe = regexp.MustCompile(`\d+`)

// lookFixed finds the file at path; a * in the path picks the match with
// the highest version number (Python313 before Python39).
func lookFixed(path string) (string, error) {
	if !strings.Contains(path, "*") {
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() {
			return path, nil
		}
		return "", errors.New("not found: " + path)
	}
	matches, _ := filepath.Glob(path)
	var files []string
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.Mode().IsRegular() {
			files = append(files, m)
		}
	}
	if len(files) == 0 {
		return "", errors.New("not found: " + path)
	}
	slices.SortFunc(files, func(a, b string) int { return compareVersions(b, a) })
	return files[0], nil
}

// compareVersions compares the numbers in two paths one by one.
func compareVersions(a, b string) int {
	na, nb := digitsRe.FindAllString(a, -1), digitsRe.FindAllString(b, -1)
	for i := 0; i < len(na) && i < len(nb); i++ {
		x, _ := strconv.Atoi(na[i])
		y, _ := strconv.Atoi(nb[i])
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}
