package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var grepLineRe = regexp.MustCompile(`^[\w/.\-]+:\d+:`)
var grepLineDashRe = regexp.MustCompile(`^[\w/.\-]+:\d+-`)

// compressOutput detects the output type and applies the appropriate compression.
// Returns the original string if no compression applies or if compressed version is longer.
func compressOutput(s string) string {
	if s == "" {
		return s
	}

	if isGoTestOutput(s) {
		return shorterOf(s, compressGoTestOutput(s))
	}
	if isGrepOutput(s) {
		return shorterOf(s, compressGrepOutput(s))
	}
	if isPathListOutput(s) {
		return shorterOf(s, compressPathListOutput(s))
	}
	return s
}

// shorterOf returns the compressed version if it's shorter, otherwise original.
func shorterOf(original, compressed string) string {
	if len(compressed) < len(original) {
		return compressed
	}
	return original
}

// isGoTestOutput detects go test -v output.
func isGoTestOutput(s string) bool {
	return strings.Contains(s, "=== RUN") &&
		(strings.Contains(s, "--- PASS") || strings.Contains(s, "--- FAIL"))
}

// isGrepOutput detects grep/rg output (file:line:content or file:line-content).
func isGrepOutput(s string) bool {
	lines := strings.Split(s, "\n")
	nonEmpty := 0
	matching := 0
	for _, line := range lines {
		if line == "" {
			continue
		}
		nonEmpty++
		if grepLineRe.MatchString(line) || grepLineDashRe.MatchString(line) {
			matching++
		}
	}
	if nonEmpty == 0 {
		return false
	}
	return float64(matching)/float64(nonEmpty) >= 0.8
}

// isPathListOutput detects a list of bare paths.
func isPathListOutput(s string) bool {
	lines := strings.Split(s, "\n")
	nonEmpty := 0
	paths := 0
	for _, line := range lines {
		if line == "" {
			continue
		}
		nonEmpty++
		if (strings.HasPrefix(line, "/") || strings.HasPrefix(line, "./")) && !strings.Contains(line, ":") {
			paths++
		}
	}
	if nonEmpty == 0 {
		return false
	}
	return float64(paths)/float64(nonEmpty) > 0.8
}

// compressGoTestOutput merges PASS subtests and preserves FAIL details.
func compressGoTestOutput(s string) string {
	lines := strings.Split(s, "\n")
	var result []string
	passCount := 0

	for i := 0; i < len(lines); i++ {
		line := lines[i]
		switch {
		case strings.HasPrefix(line, "--- PASS"):
			passCount++
		case strings.HasPrefix(line, "--- FAIL"):
			// Keep FAIL line and its indented sub-lines.
			result = append(result, line)
			for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], "\t") || strings.HasPrefix(lines[i+1], "    ")) {
				i++
				result = append(result, lines[i])
			}
		case strings.HasPrefix(line, "=== RUN"):
			// Skip RUN lines (implied by PASS/FAIL).
		default:
			result = append(result, line)
		}
	}

	if passCount > 0 {
		// Insert summary before the final PASS/ok line.
		inserted := false
		for j := len(result) - 1; j >= 0; j-- {
			if result[j] == "PASS" || strings.HasPrefix(result[j], "ok ") {
				result = append(result[:j], append([]string{fmt.Sprintf("%d PASS (subtests merged)", passCount)}, result[j:]...)...)
				inserted = true
				break
			}
		}
		if !inserted {
			result = append(result, fmt.Sprintf("%d PASS (subtests merged)", passCount))
		}
	}

	return strings.Join(result, "\n")
}

// compressGrepOutput groups grep results by file, merging duplicate line content.
func compressGrepOutput(s string) string {
	lines := strings.Split(s, "\n")

	type fileGroup struct {
		lines map[string]int
		order []string
	}
	fileMap := make(map[string]*fileGroup)
	var fileOrder []string

	for _, line := range lines {
		if line == "" {
			continue
		}
		file, content, ok := parseGrepLine(line)
		if !ok {
			continue
		}
		group, exists := fileMap[file]
		if !exists {
			group = &fileGroup{lines: make(map[string]int)}
			fileMap[file] = group
			fileOrder = append(fileOrder, file)
		}
		if group.lines[content] == 0 {
			group.order = append(group.order, content)
		}
		group.lines[content]++
	}

	if len(fileOrder) == 0 {
		return s
	}

	var buf bytes.Buffer
	for _, file := range fileOrder {
		group := fileMap[file]
		buf.WriteString(file + ":\n")
		for _, content := range group.order {
			count := group.lines[content]
			if count > 1 {
				fmt.Fprintf(&buf, "  %d× %s\n", count, content)
			} else {
				buf.WriteString("  " + content + "\n")
			}
		}
	}
	return buf.String()
}

// parseGrepLine parses a grep output line into file and content.
func parseGrepLine(line string) (file, content string, ok bool) {
	idx := strings.Index(line, ":")
	if idx <= 0 {
		return "", "", false
	}
	rest := line[idx+1:]
	// Find the line number separator (: or -)
	secondColon := strings.Index(rest, ":")
	dashIdx := strings.Index(rest, "-")
	sepIdx := -1
	if secondColon >= 0 && (dashIdx < 0 || secondColon < dashIdx) {
		sepIdx = secondColon
	} else if dashIdx >= 0 {
		sepIdx = dashIdx
	}
	if sepIdx <= 0 {
		return "", "", false
	}
	lineNum := rest[:sepIdx]
	for _, c := range lineNum {
		if c < '0' || c > '9' {
			return "", "", false
		}
	}
	file = line[:idx]
	content = rest[sepIdx+1:]
	return file, content, true
}

// compressPathListOutput extracts common directory prefix and groups paths.
func compressPathListOutput(s string) string {
	lines := strings.Split(s, "\n")
	var paths []string
	for _, line := range lines {
		if line != "" {
			paths = append(paths, line)
		}
	}
	if len(paths) < 2 {
		return s
	}

	prefix := commonPathPrefix(paths)
	if prefix == "" || prefix == "/" {
		return s
	}

	// Group by immediate parent directory relative to prefix.
	dirFiles := make(map[string]int)
	var dirOrder []string
	for _, p := range paths {
		rel := strings.TrimPrefix(p, prefix)
		dir := filepath.Dir(rel)
		if dir == "." {
			dir = ""
		}
		if _, seen := dirFiles[dir]; !seen {
			dirOrder = append(dirOrder, dir)
		}
		dirFiles[dir]++
	}

	if len(dirOrder) <= 1 {
		// Only one directory group; compression may not help much.
		return s
	}

	var buf bytes.Buffer
	buf.WriteString(prefix + "/\n")
	sort.Strings(dirOrder)
	for _, dir := range dirOrder {
		count := dirFiles[dir]
		if dir == "" {
			fmt.Fprintf(&buf, "  %d files\n", count)
		} else {
			fmt.Fprintf(&buf, "  %s/ (%d files)\n", dir, count)
		}
	}
	return buf.String()
}

// commonPathPrefix finds the longest common directory prefix among paths.
func commonPathPrefix(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	prefix := paths[0]
	for i := 1; i < len(paths); i++ {
		for !strings.HasPrefix(paths[i], prefix) {
			if len(prefix) == 0 {
				return ""
			}
			prefix = prefix[:len(prefix)-1]
		}
	}
	lastSlash := strings.LastIndex(prefix, "/")
	if lastSlash > 0 {
		return prefix[:lastSlash]
	}
	return prefix
}

// truncateOutput caps output at limit bytes, appending a truncation marker.
func truncateOutput(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	return s[:limit] + "\n[output truncated]", true
}
