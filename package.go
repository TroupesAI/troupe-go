package troupe

import (
	"archive/zip"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
)

// Package holds the story and files of a package (Format 12.3). ReadSession
// reads its session. Story is nil without a story.json, or when ReadStory
// would return none.
type Package struct {
	Story          *Story
	StoryJSON      []byte   // story.json as written
	SessionPackage bool     // session.jsonl is present
	Files          []string // paths of all other package files, sorted
	files          map[string]*zip.File
	version        string
	storyID        string // the ID of a story that passed its checks
}

// Open opens a file of the package by exact path, including either root
// document. It reads the io.ReaderAt given to ReadPackage, which must stay
// unchanged, and is safe for concurrent use. Its error is an fs.ErrNotExist
// when path names no file of the package.
func (p *Package) Open(path string) (io.ReadCloser, error) {
	f := p.files[path]
	if f == nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	return f.Open()
}

// ReadPackage checks the ZIP archive of size bytes in r, then reads and
// checks its story.json (Format 15.3), leaving a session to
// Package.ReadSession. The package is nil if the archive fails. A diagnostic
// names story.json or, for a broken ZIP entry, its path when it is a package
// path. The error is r's.
//
// Before it judges the limit on entries (Format 14), it parses the archive's
// central directory, which takes memory proportional to the packed size.
func ReadPackage(r io.ReaderAt, size int64) (*Package, []Diagnostic, error) {
	return readPackageAs(r, size, Version)
}

func readPackageAs(r io.ReaderAt, size int64, version string) (*Package, []Diagnostic, error) {
	src := &source{r: r}
	p, diags := src.archive(size)
	if src.err != nil {
		return nil, nil, src.err
	}
	if p == nil {
		return nil, sortDiagnostics(diags), nil
	}
	p.version = version
	if p.files["story.json"] == nil {
		return p, nil, nil
	}
	f, err := p.Open("story.json")
	if err != nil {
		return nil, nil, err
	}
	rd := p.reader("story.json")
	p.Story, p.StoryJSON, err = rd.story(f)
	if err := cmp.Or(err, f.Close()); err != nil {
		return nil, nil, err
	}
	diags = rd.diagnostics()
	if len(diags) == 0 {
		p.storyID = p.Story.ID
	}
	return p, diags, nil
}

// ReadSession reads and checks session.jsonl as ReadPackageSession does. Its
// story.id must also match the package's story when both have one (Format
// 12.3). A session can take many times its size in memory, so a caller with a
// lower limit than Format 14 measures it with Open first. The error is an
// fs.ErrNotExist when there is no session, or a failure to read the package.
func (p *Package) ReadSession() (*Session, []Diagnostic, error) {
	f, err := p.Open("session.jsonl")
	if err != nil {
		return nil, nil, err
	}
	rd := p.reader("session.jsonl")
	s, err := rd.session(f)
	if err := cmp.Or(err, f.Close()); err != nil {
		return nil, nil, err
	}
	if s != nil && s.Header.Story.ID != "" && p.storyID != "" && s.Header.Story.ID != p.storyID {
		s = nil
		rd.diags = []Diagnostic{{Code: CodeUnreadable, Line: 1, Pointer: "/story/id"}}
	}
	return s, rd.diagnostics(), nil
}

func (p *Package) reader(file string) reader {
	return packageReader(p.version, file, slices.Collect(maps.Keys(p.files)))
}

func (src *source) archive(size int64) (*Package, []Diagnostic) {
	unread := []Diagnostic{{Code: CodeUnreadable}}
	if size > maxPackedSize {
		return nil, unread
	}
	zr, err := zip.NewReader(src, size)
	// Format 12.3's rules on names are checked below, whatever GODEBUG says.
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, unread
	}
	// archive/zip checks the count an archive states only modulo 65,536.
	if len(zr.File) > maxZipEntries {
		return nil, unread
	}
	names := make([]string, len(zr.File))
	var unpacked uint64
	for i, f := range zr.File {
		unpacked += min(f.UncompressedSize64, maxUnpackedSize+1)
		if unpacked > maxUnpackedSize {
			return nil, unread
		}
		names[i] = f.Name
	}
	clash := clashes(names)
	p := &Package{files: map[string]*zip.File{}}
	var diags []Diagnostic
	for _, f := range zr.File {
		if clash[asciiLower(f.Name)] || !validEntry(f) || !src.localHeader(f) || !validData(f) {
			d := Diagnostic{Code: CodeUnreadable}
			if isPackageFile(f.Name) {
				d.File = f.Name
			}
			diags = append(diags, d)
			continue
		}
		if isPackageFile(f.Name) {
			p.files[f.Name] = f
			if f.Name != "story.json" && f.Name != "session.jsonl" {
				p.Files = append(p.Files, f.Name)
			}
		}
	}
	if len(diags) > 0 {
		return nil, diags
	}
	p.SessionPackage = p.files["session.jsonl"] != nil
	if !p.SessionPackage && p.files["story.json"] == nil {
		return nil, unread
	}
	slices.Sort(p.Files)
	return p, nil
}

// DataOffset reads the fixed local header at the directory's offset,
// including ZIP64 and any prefix. Capture that read because archive/zip
// doesn't expose the local name and extras (Format 12.3).
func (s *source) localHeader(f *zip.File) bool {
	var offset int64 = -1
	s.header = &offset
	end, err := f.DataOffset()
	s.header = nil
	if err != nil || offset < 0 {
		return false
	}
	var h [30]byte
	if _, err := s.ReadAt(h[:], offset); err != nil || binary.LittleEndian.Uint32(h[:]) != 0x04034b50 {
		return false
	}
	n := int(binary.LittleEndian.Uint16(h[26:]))
	m := int(binary.LittleEndian.Uint16(h[28:]))
	if n != len(f.Name) || offset+30+int64(n+m) != end {
		return false
	}
	data := make([]byte, n+m)
	_, err = s.ReadAt(data, offset+30)
	return err == nil && string(data[:n]) == f.Name && !unicodePath(data[n:])
}

func unicodePath(extra []byte) bool {
	for len(extra) >= 4 {
		if binary.LittleEndian.Uint16(extra) == 0x7075 {
			return true
		}
		n := int(binary.LittleEndian.Uint16(extra[2:])) + 4
		if n > len(extra) {
			break
		}
		extra = extra[n:]
	}
	return false
}

func validData(f *zip.File) bool {
	// archive/zip skips directories and treats a zero CRC as optional.
	// Format 12.3 checks every entry, including those outside the path grammar.
	if strings.HasSuffix(f.Name, "/") {
		entry := *f
		entry.Name = "directory"
		f = &entry
	}
	r, err := f.Open()
	if err != nil {
		return false
	}
	w := io.Discard
	crc := crc32.NewIEEE()
	if f.CRC32 == 0 {
		w = crc
	}
	// File.Open enforces the size already counted toward the unpacked cap.
	_, err = io.Copy(w, r) //nolint:gosec // G110: see above
	if cmp.Or(err, r.Close()) != nil {
		return false
	}
	return f.CRC32 != 0 || crc.Sum32() == 0
}

// validEntry reports whether a ZIP entry follows Format 12.3: no absolute path,
// .. segment or backslash, no symbolic link or encryption, and stored or
// deflated.
func validEntry(f *zip.File) bool {
	name := f.Name
	drive := len(name) >= 2 && name[1] == ':' && ('A' <= name[0] && name[0] <= 'Z' || 'a' <= name[0] && name[0] <= 'z')
	absolute := strings.HasPrefix(name, "/") || drive
	return !absolute && !unicodePath(f.Extra) &&
		!strings.Contains(name, `\`) &&
		!strings.Contains("/"+name+"/", "/../") &&
		f.Mode()&fs.ModeSymlink == 0 &&
		f.Flags&0x1 == 0 && // encrypted
		(f.Method == zip.Store || f.Method == zip.Deflate)
}

// clashes returns, in ASCII lowercase, the names that clash with another
// (Format 12.3): compared ASCII case-insensitively, the two are equal, or one
// followed by / starts the other. It sorts the names and scans each folder
// once, since looking up each name's folders would take time quadratic in a
// name of many segments.
func clashes(names []string) map[string]bool {
	folded := make([]string, len(names))
	for i, name := range names {
		folded[i] = asciiLower(name)
	}
	slices.Sort(folded)
	clash := map[string]bool{}
	inside := make([]bool, len(folded)) // whether a name starts with another followed by /
	for i, name := range folded {
		if i+1 < len(folded) && folded[i+1] == name {
			clash[name] = true
		}
		// Scanned already: by the name before, or, for a name inside
		// another's folder, with that folder, which holds this one's.
		if inside[i] || i > 0 && folded[i-1] == name {
			continue
		}
		folder := name + "/"
		start, _ := slices.BinarySearch(folded, folder)
		j := start
		for ; j < len(folded) && strings.HasPrefix(folded[j], folder); j++ {
			clash[folded[j]], inside[j] = true, true
		}
		if j > start {
			clash[name] = true
		}
	}
	return clash
}

// asciiLower returns name with A to Z as a to z, byte by byte, so a name that
// isn't UTF-8 keeps its other bytes (Format 12.3).
func asciiLower(name string) string {
	b := []byte(name)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// source records the first error of a caller's io.ReaderAt, so a failure to
// read is told apart from an archive that isn't valid.
type source struct {
	r      io.ReaderAt
	header *int64    // set only while checking a local header, before any concurrent use
	once   sync.Once // Package.Open reads concurrently
	err    error
}

func (s *source) ReadAt(p []byte, off int64) (int, error) {
	if s.header != nil && *s.header < 0 {
		*s.header = off
	}
	n, err := s.r.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) {
		s.once.Do(func() { s.err = err })
	}
	return n, err
}

// CheckPackagePaths checks a proposed list of package file paths for valid
// names, clashes and the file count limit (Format 12.3, 14). Include every
// retained path and any root documents. A partial list need not have a root.
func CheckPackagePaths(paths []string) error {
	for i, path := range paths {
		if err := checkPath(path, i); err != nil {
			return err
		}
	}
	return checkClashes(paths)
}

func checkPath(path string, count int) error {
	if !isPackageFile(path) {
		return fmt.Errorf("troupe: %q isn't a package path", path)
	}
	if count == maxZipEntries {
		return errors.New("troupe: the package is over its limit of files")
	}
	return nil
}

func checkClashes(paths []string) error {
	clash := clashes(paths)
	if len(clash) == 0 {
		return nil
	}
	for _, path := range slices.Sorted(slices.Values(paths)) {
		if clash[asciiLower(path)] {
			return fmt.Errorf("troupe: %q clashes with another file's path", path)
		}
	}
	return nil
}

// PackageWriter writes a package, a ZIP archive whose layout, names and
// limits follow Format 12.3 and 14. It writes each file as given, so the
// documents it holds conform only when the caller's do, and the caller
// creates the root documents and every file a path in them names
// (Format 12.3). A caller that rewrites a package also creates the files
// nothing names, which a writer keeps, but for those of extensions the caller
// implements.
type PackageWriter struct {
	zw       *zip.Writer
	paths    []string
	root     bool // whether either root document is present
	unpacked int64
	err      error // the first failure, after which nothing written is a package, or that Close ran
}

// NewPackageWriter returns a PackageWriter that writes to w.
func NewPackageWriter(w io.Writer) *PackageWriter {
	return &PackageWriter{zw: zip.NewWriter(&packedWriter{w: w})}
}

// Create adds the package's file at path, such as "story.json",
// "session.jsonl" or "images/a.webp", and returns a writer
// for its content until the next Create or Close. Its error is for a path that
// isn't a package path, for a file past the package's 10,000, or the
// writer's. Close judges how the paths clash.
func (pw *PackageWriter) Create(path string) (io.Writer, error) {
	if pw.err != nil {
		return nil, pw.err
	}
	if err := checkPath(path, len(pw.paths)); err != nil {
		return nil, err
	}
	w, err := pw.zw.Create(path)
	if err != nil {
		pw.err = err
		return nil, err
	}
	pw.paths = append(pw.paths, path)
	pw.root = pw.root || path == "story.json" || path == "session.jsonl"
	return &packageFile{pw, w}, nil
}

// Close finishes the package, after which Create fails. Its error is for a
// package without a root document, for two paths that, compared ASCII
// case-insensitively, are equal, or where one followed by / starts the other
// (Format 12.3), for a package past either size limit, or the writer's.
func (pw *PackageWriter) Close() error {
	if pw.err != nil {
		return pw.err
	}
	pw.err = errors.New("troupe: the package is closed")
	if !pw.root {
		return errors.New("troupe: the package has no root document")
	}
	if err := checkClashes(pw.paths); err != nil {
		return err
	}
	return pw.zw.Close()
}

// packageFile writes a file's content, counting it toward the package's
// unpacked size, which it fails past (Format 14).
type packageFile struct {
	pw *PackageWriter
	w  io.Writer
}

func (f *packageFile) Write(p []byte) (int, error) {
	if f.pw.err != nil {
		return 0, f.pw.err
	}
	if f.pw.unpacked += int64(len(p)); f.pw.unpacked > maxUnpackedSize {
		f.pw.err = errors.New("troupe: the package is over its unpacked size")
		return 0, f.pw.err
	}
	n, err := f.w.Write(p)
	if err != nil {
		f.pw.err = err
	}
	return n, err
}

// packedWriter counts the central directory and other ZIP overhead too (Format 14).
type packedWriter struct {
	w    io.Writer
	size int64
}

func (w *packedWriter) Write(p []byte) (int, error) {
	w.size += int64(len(p))
	if w.size > maxPackedSize {
		return 0, errors.New("troupe: the package is over its packed size")
	}
	return w.w.Write(p)
}
