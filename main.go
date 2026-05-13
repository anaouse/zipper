package main

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const version = "1.2.0"

const banner = `
  ███████╗██╗██████╗ ██████╗ ███████╗██████╗
  ╚══███╔╝██║██╔══██╗██╔══██╗██╔════╝██╔══██╗
    ███╔╝ ██║██████╔╝██████╔╝█████╗  ██████╔╝
   ███╔╝  ██║██╔═══╝ ██╔═══╝ ██╔══╝  ██╔══██╗
  ███████╗██║██║     ██║     ███████╗██║  ██║
  ╚══════╝╚═╝╚═╝     ╚═╝     ╚══════╝╚═╝  ╚═╝
  Windows CLI Zip Tool v` + version + `
`

const help = `
用法:
  zipper <命令> [选项] <参数>

命令:
  zip   <输出.zip> <文件/目录...>   压缩文件或目录
  unzip <输入.zip> [目标目录]       解压缩文件
  list  <输入.zip>                  列出压缩包内容
  info  <输入.zip>                  显示压缩包信息

选项:
  -l, --level <0-9>        压缩级别 (0=不压缩, 9=最高压缩, 默认=6)
  -v, --verbose            显示详细输出
  --no-gitignore           忽略 .gitignore 规则，压缩所有文件
  -x, --exclude <路径>     排除指定文件或目录（可多次使用）
  -h, --help               显示帮助信息
  --version                显示版本号

备注:
  压缩目录时会自动读取目录内的 .gitignore 文件（支持嵌套子目录），
  被忽略的文件和目录将跳过压缩。使用 --no-gitignore 可关闭此行为。
  --exclude 支持相对路径、绝对路径，可重复使用来排除多个路径。

示例:
  zipper zip output.zip ./myfolder
  zipper zip -l 9 archive.zip file1.txt file2.txt
  zipper zip --no-gitignore archive.zip ./myfolder
  zipper zip archive.zip ../myproject -x ../myproject/exclude_dir
  zipper zip archive.zip ../myproject -x ../myproject/logs -x ../myproject/tmp
  zipper unzip archive.zip ./output
  zipper list archive.zip
  zipper info archive.zip
`

type Options struct {
	Level       int
	Verbose     bool
	NoGitignore bool
	Excludes    []string // absolute paths to exclude
}

func main() {
	fmt.Print(banner)

	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(help)
		os.Exit(0)
	}

	// Parse global flags
	opts := Options{Level: 6}
	remaining := []string{}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			fmt.Print(help)
			os.Exit(0)
		case "--version":
			fmt.Printf("zipper v%s\n", version)
			os.Exit(0)
		case "-v", "--verbose":
			opts.Verbose = true
		case "-l", "--level":
			if i+1 < len(args) {
				i++
				lvl, err := strconv.Atoi(args[i])
				if err != nil || lvl < 0 || lvl > 9 {
					fatal("❌ 压缩级别必须在 0-9 之间")
				}
				opts.Level = lvl
			}
		case "--no-gitignore":
			opts.NoGitignore = true
		case "-x", "--exclude":
			if i+1 < len(args) {
				i++
				abs, err := filepath.Abs(args[i])
				if err != nil {
					fatal("❌ 无效的排除路径: %s", args[i])
				}
				opts.Excludes = append(opts.Excludes, abs)
			} else {
				fatal("❌ --exclude 需要指定一个路径")
			}
		default:
			remaining = append(remaining, args[i])
		}
	}

	if len(remaining) == 0 {
		fmt.Print(help)
		os.Exit(1)
	}

	command := remaining[0]
	cmdArgs := remaining[1:]

	switch command {
	case "zip":
		if len(cmdArgs) < 2 {
			fatal("❌ 用法: zipper zip <输出.zip> <文件/目录...>")
		}
		cmdZip(cmdArgs[0], cmdArgs[1:], opts)

	case "unzip":
		if len(cmdArgs) < 1 {
			fatal("❌ 用法: zipper unzip <输入.zip> [目标目录]")
		}
		dest := "."
		if len(cmdArgs) >= 2 {
			dest = cmdArgs[1]
		}
		cmdUnzip(cmdArgs[0], dest, opts)

	case "list":
		if len(cmdArgs) < 1 {
			fatal("❌ 用法: zipper list <输入.zip>")
		}
		cmdList(cmdArgs[0])

	case "info":
		if len(cmdArgs) < 1 {
			fatal("❌ 用法: zipper info <输入.zip>")
		}
		cmdInfo(cmdArgs[0])

	default:
		fmt.Printf("❌ 未知命令: %s\n", command)
		fmt.Print(help)
		os.Exit(1)
	}
}

// ─── ZIP ──────────────────────────────────────────────────────────────────────

func cmdZip(output string, sources []string, opts Options) {
	if !strings.HasSuffix(strings.ToLower(output), ".zip") {
		output += ".zip"
	}

	// Validate sources
	for _, src := range sources {
		if _, err := os.Stat(src); err != nil {
			fatal("❌ 找不到文件或目录: %s", src)
		}
	}

	fmt.Printf("📦 正在创建压缩包: %s (压缩级别: %d)\n", output, opts.Level)
	if !opts.NoGitignore {
		fmt.Printf("🔍 已启用 .gitignore 过滤\n")
	}
	if len(opts.Excludes) > 0 {
		fmt.Printf("🚫 手动排除 %d 个路径:\n", len(opts.Excludes))
		for _, ex := range opts.Excludes {
			fmt.Printf("   - %s\n", ex)
		}
	}
	start := time.Now()

	f, err := os.Create(output)
	check(err, "创建输出文件失败")
	defer f.Close()

	w := zip.NewWriter(f)
	defer w.Close()

	totalFiles := 0
	var totalSize int64
	var skippedFiles int

	for _, src := range sources {
		info, _ := os.Stat(src)
		if info.IsDir() {
			// Pass a blank root matcher; addDir will load .gitignore for this dir
			root := &GitignoreMatcher{opts: &opts}
			absDir, _ := filepath.Abs(src)
			root.dir = absDir
			count, size, skipped := addDir(w, src, filepath.Base(src), opts, root)
			totalFiles += count
			totalSize += size
			skippedFiles += skipped
		} else {
			size := addFile(w, src, filepath.Base(src), opts)
			totalFiles++
			totalSize += size
		}
	}

	elapsed := time.Since(start)
	outInfo, _ := os.Stat(output)
	outSize := outInfo.Size()

	ratio := 0.0
	if totalSize > 0 {
		ratio = (1 - float64(outSize)/float64(totalSize)) * 100
	}

	fmt.Printf("\n✅ 压缩完成!\n")
	fmt.Printf("   文件数量: %d\n", totalFiles)
	if skippedFiles > 0 {
		fmt.Printf("   已跳过:   %d\n", skippedFiles)
	}
	fmt.Printf("   原始大小: %s\n", formatSize(totalSize))
	fmt.Printf("   压缩后:   %s\n", formatSize(outSize))
	fmt.Printf("   压缩率:   %.1f%%\n", ratio)
	fmt.Printf("   耗时:     %s\n", elapsed.Round(time.Millisecond))
}

func addDir(w *zip.Writer, dir, base string, opts Options, parentMatcher *GitignoreMatcher) (int, int64, int) {
	count := 0
	var size int64
	skipped := 0

	// Create a matcher for this exact directory: inherit parent patterns, then load own .gitignore
	absDir, _ := filepath.Abs(dir)
	matcher := &GitignoreMatcher{
		dir:      absDir,
		patterns: append([]ignorePattern(nil), parentMatcher.patterns...),
		opts:     parentMatcher.opts,
	}
	matcher.load(absDir) // load .gitignore in this dir (if any)

	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Printf("  ⚠️  无法读取目录 %s: %v\n", dir, err)
		return 0, 0, 0
	}
	for _, entry := range entries {
		fullPath := filepath.Join(dir, entry.Name())
		zipPath := base + "/" + entry.Name()

		if matcher.ignored(fullPath, entry.IsDir()) {
			if opts.Verbose {
				fmt.Printf("  ✗ %-40s (gitignore)\n", zipPath)
			}
			skipped++
			continue
		}

		if isExcluded(fullPath, opts.Excludes) {
			if opts.Verbose {
				fmt.Printf("  ✗ %-40s (--exclude)\n", zipPath)
			}
			skipped++
			continue
		}

		if entry.IsDir() {
			c, s, sk := addDir(w, fullPath, zipPath, opts, matcher)
			count += c
			size += s
			skipped += sk
		} else {
			s := addFile(w, fullPath, zipPath, opts)
			count++
			size += s
		}
	}
	return count, size, skipped
}

func addFile(w *zip.Writer, src, zipPath string, opts Options) int64 {
	f, err := os.Open(src)
	if err != nil {
		fmt.Printf("  ⚠️  跳过 %s: %v\n", src, err)
		return 0
	}
	defer f.Close()

	info, _ := f.Stat()

	fh, err := zip.FileInfoHeader(info)
	if err != nil {
		fmt.Printf("  ⚠️  跳过 %s: %v\n", src, err)
		return 0
	}
	fh.Name = zipPath
	fh.Method = zip.Deflate

	writer, err := w.CreateHeader(fh)
	if err != nil {
		fmt.Printf("  ⚠️  跳过 %s: %v\n", src, err)
		return 0
	}

	n, err := io.Copy(writer, f)
	if err != nil {
		fmt.Printf("  ⚠️  写入 %s 时出错: %v\n", src, err)
		return 0
	}

	if opts.Verbose {
		fmt.Printf("  + %-40s %s\n", zipPath, formatSize(n))
	}

	return n
}

// ─── UNZIP ────────────────────────────────────────────────────────────────────

func cmdUnzip(input, dest string, opts Options) {
	r, err := zip.OpenReader(input)
	check(err, "打开压缩包失败")
	defer r.Close()

	if err := os.MkdirAll(dest, 0755); err != nil {
		fatal("❌ 创建目标目录失败: %v", err)
	}

	fmt.Printf("📂 正在解压: %s → %s\n", input, dest)
	start := time.Now()

	count := 0
	var totalSize int64

	for _, f := range r.File {
		outPath := filepath.Join(dest, filepath.FromSlash(f.Name))

		// Security: prevent zip slip
		if !strings.HasPrefix(outPath, filepath.Clean(dest)+string(os.PathSeparator)) {
			fmt.Printf("  ⚠️  跳过不安全路径: %s\n", f.Name)
			continue
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(outPath, f.Mode())
			continue
		}

		os.MkdirAll(filepath.Dir(outPath), 0755)

		rc, err := f.Open()
		if err != nil {
			fmt.Printf("  ⚠️  跳过 %s: %v\n", f.Name, err)
			continue
		}

		out, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, f.Mode())
		if err != nil {
			rc.Close()
			fmt.Printf("  ⚠️  创建文件失败 %s: %v\n", outPath, err)
			continue
		}

		n, _ := io.Copy(out, rc)
		out.Close()
		rc.Close()

		count++
		totalSize += n

		if opts.Verbose {
			fmt.Printf("  → %-40s %s\n", f.Name, formatSize(n))
		}
	}

	elapsed := time.Since(start)
	fmt.Printf("\n✅ 解压完成!\n")
	fmt.Printf("   解压文件: %d\n", count)
	fmt.Printf("   总大小:   %s\n", formatSize(totalSize))
	fmt.Printf("   耗时:     %s\n", elapsed.Round(time.Millisecond))
}

// ─── LIST ─────────────────────────────────────────────────────────────────────

func cmdList(input string) {
	r, err := zip.OpenReader(input)
	check(err, "打开压缩包失败")
	defer r.Close()

	fmt.Printf("📋 压缩包内容: %s\n\n", input)
	fmt.Printf("  %-50s %10s  %s\n", "文件名", "大小", "修改时间")
	fmt.Printf("  %s\n", strings.Repeat("─", 80))

	var totalSize uint64
	for _, f := range r.File {
		mod := f.Modified.Format("2006-01-02 15:04")
		name := f.Name
		if f.FileInfo().IsDir() {
			name += "/"
			fmt.Printf("  %-50s %10s  %s\n", name, "[目录]", mod)
		} else {
			fmt.Printf("  %-50s %10s  %s\n", name, formatSize(int64(f.UncompressedSize64)), mod)
			totalSize += f.UncompressedSize64
		}
	}

	fmt.Printf("  %s\n", strings.Repeat("─", 80))
	fmt.Printf("  共 %d 个条目，总大小: %s\n", len(r.File), formatSize(int64(totalSize)))
}

// ─── INFO ─────────────────────────────────────────────────────────────────────

func cmdInfo(input string) {
	r, err := zip.OpenReader(input)
	check(err, "打开压缩包失败")
	defer r.Close()

	stat, _ := os.Stat(input)

	var compressedTotal, uncompressedTotal uint64
	fileCount, dirCount := 0, 0

	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			dirCount++
		} else {
			fileCount++
			compressedTotal += f.CompressedSize64
			uncompressedTotal += f.UncompressedSize64
		}
	}

	ratio := 0.0
	if uncompressedTotal > 0 {
		ratio = (1 - float64(compressedTotal)/float64(uncompressedTotal)) * 100
	}

	fmt.Printf("ℹ️  压缩包信息: %s\n\n", input)
	fmt.Printf("  文件路径:   %s\n", input)
	fmt.Printf("  文件大小:   %s\n", formatSize(stat.Size()))
	fmt.Printf("  修改时间:   %s\n", stat.ModTime().Format("2006-01-02 15:04:05"))
	fmt.Printf("  文件数量:   %d\n", fileCount)
	fmt.Printf("  目录数量:   %d\n", dirCount)
	fmt.Printf("  原始大小:   %s\n", formatSize(int64(uncompressedTotal)))
	fmt.Printf("  压缩大小:   %s\n", formatSize(int64(compressedTotal)))
	fmt.Printf("  压缩率:     %.1f%%\n", ratio)
}

// ─── GITIGNORE ENGINE ─────────────────────────────────────────────────────────
//
// Supports the following .gitignore pattern features:
//   - Blank lines and # comments are ignored
//   - Leading ! negates a pattern
//   - Trailing / means directory-only match
//   - ** matches across directory separators
//   - * matches within a single path component
//   - ? matches a single character
//   - [abc] character classes
//   - Patterns without / are matched against the file name only
//   - Patterns with / are matched against the path relative to the .gitignore file
//   - Rules are inherited from parent directories (child rules take precedence)

type ignorePattern struct {
	pattern string // cleaned pattern
	negate  bool   // leading !
	dirOnly bool   // trailing /
	rooted  bool   // contains / (other than trailing)
	raw     string // original for debug
}

type GitignoreMatcher struct {
	dir      string // absolute dir this matcher owns
	patterns []ignorePattern
	opts     *Options
}

// newGitignoreMatcher creates a root matcher for the given directory.
func newGitignoreMatcher(absDir string, opts Options) *GitignoreMatcher {
	m := &GitignoreMatcher{dir: absDir, opts: &opts}
	m.load(absDir)
	return m
}

// child returns a new matcher for a subdirectory, inheriting parent patterns.
func (m *GitignoreMatcher) child(absSubDir string) *GitignoreMatcher {
	if m.opts.NoGitignore {
		return m
	}
	child := &GitignoreMatcher{
		dir:      absSubDir,
		patterns: append([]ignorePattern(nil), m.patterns...), // copy parent rules
		opts:     m.opts,
	}
	child.load(absSubDir)
	return child
}

// load reads a .gitignore in the given directory and appends patterns.
func (m *GitignoreMatcher) load(dir string) {
	if m.opts.NoGitignore {
		return
	}
	giPath := filepath.Join(dir, ".gitignore")
	data, err := os.ReadFile(giPath)
	if err != nil {
		return // no .gitignore, that's fine
	}
	for _, line := range strings.Split(string(data), "\n") {
		p := parsePattern(strings.TrimRight(line, "\r"))
		if p != nil {
			m.patterns = append(m.patterns, *p)
		}
	}
}

func parsePattern(line string) *ignorePattern {
	// Blank lines and comments
	if line == "" || strings.HasPrefix(line, "#") {
		return nil
	}
	p := ignorePattern{raw: line}

	// Negation
	if strings.HasPrefix(line, "!") {
		p.negate = true
		line = line[1:]
	} else if strings.HasPrefix(line, `\!`) {
		line = line[1:] // escaped !
	}

	// Trailing slash = dir only
	if strings.HasSuffix(line, "/") {
		p.dirOnly = true
		line = strings.TrimSuffix(line, "/")
	}

	// If pattern contains a slash (not at end after trim), it's rooted
	if strings.Contains(line, "/") {
		p.rooted = true
		line = strings.TrimPrefix(line, "/")
	}

	p.pattern = line
	return &p
}

// ignored reports whether the given absolute path should be ignored.
func (m *GitignoreMatcher) ignored(absPath string, isDir bool) bool {
	if m.opts.NoGitignore || len(m.patterns) == 0 {
		return false
	}

	// Ensure absPath is actually absolute
	if !filepath.IsAbs(absPath) {
		absPath, _ = filepath.Abs(absPath)
	}

	// Path relative to the matcher's directory, using forward slashes
	rel, err := filepath.Rel(m.dir, absPath)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	name := filepath.Base(rel)

	result := false
	for _, p := range m.patterns {
		if p.dirOnly && !isDir {
			continue
		}
		var matched bool
		if p.rooted || strings.Contains(p.pattern, "/") {
			// Match against full relative path
			matched = globMatch(p.pattern, rel)
		} else {
			// Match against file/dir name only
			matched = globMatch(p.pattern, name)
		}
		if matched {
			result = !p.negate
		}
	}
	return result
}

// globMatch implements gitignore-style glob matching with ** support.
func globMatch(pattern, name string) bool {
	// Fast path: no wildcards
	if !strings.ContainsAny(pattern, "*?[") {
		return pattern == name || strings.HasSuffix(name, "/"+pattern)
	}
	return doubleStarMatch(pattern, name)
}

// doubleStarMatch handles ** by splitting on it and matching each segment.
func doubleStarMatch(pattern, name string) bool {
	if !strings.Contains(pattern, "**") {
		return singleStarMatch(pattern, name)
	}
	parts := strings.SplitN(pattern, "**", 2)
	left, right := parts[0], parts[1]

	// Remove leading slash from right part
	right = strings.TrimPrefix(right, "/")

	if left == "" {
		// **/<rest> - match at any depth
		if right == "" {
			return true
		}
		// Try matching right against name and every suffix of name
		if singleStarMatch(right, name) {
			return true
		}
		for i, c := range name {
			if c == '/' {
				if doubleStarMatch(right, name[i+1:]) {
					return true
				}
			}
		}
		return false
	}
	// left/** ... name must start with left prefix
	if !strings.HasPrefix(name, left) {
		return false
	}
	return doubleStarMatch(right, name[len(left):])
}

// singleStarMatch handles *, ?, [...] within a single path segment.
func singleStarMatch(pattern, name string) bool {
	// filepath.Match handles * (not crossing /), ?, and [...]
	// We use it segment by segment
	matched, err := filepath.Match(pattern, name)
	if err != nil {
		return false
	}
	return matched
}

// ─── HELPERS ──────────────────────────────────────────────────────────────────

func isExcluded(path string, excludes []string) bool {
	if len(excludes) == 0 {
		return false
	}
	abs := path
	if !filepath.IsAbs(abs) {
		abs, _ = filepath.Abs(abs)
	}
	abs = filepath.Clean(abs)
	for _, ex := range excludes {
		ex = filepath.Clean(ex)
		// Exact match, or path is inside an excluded directory
		if abs == ex || strings.HasPrefix(abs, ex+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func formatSize(n int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)
	switch {
	case n >= GB:
		return fmt.Sprintf("%.2f GB", float64(n)/float64(GB))
	case n >= MB:
		return fmt.Sprintf("%.2f MB", float64(n)/float64(MB))
	case n >= KB:
		return fmt.Sprintf("%.2f KB", float64(n)/float64(KB))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func check(err error, msg string) {
	if err != nil {
		fatal("❌ %s: %v", msg, err)
	}
}

func fatal(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
