package soloist

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Exe is the name of Soloist's program here.
func Exe() string {
	if runtime.GOOS == "windows" {
		return "soloist.exe"
	}
	return "soloist"
}

// archives are the names of Spotify's downloads, by system.
var archives = map[string]string{
	"linux/amd64":   "soloist_release_x86_64.tar.gz",
	"linux/arm64":   "soloist_release_arm64.tar.gz",
	"linux/arm":     "soloist_release_arm32.tar.gz",
	"darwin/arm64":  "soloist_release_osx_arm64.tar.gz",
	"windows/amd64": "soloist_release_windows_x86_64.zip",
}

// Archive is the name of Spotify's download for this computer, "" when
// there is none.
func Archive() string { return archives[runtime.GOOS+"/"+runtime.GOARCH] }

// FindDownload returns the newest download of Soloist for this computer
// in a directory, "" for none. A browser numbers a second one, as in
// "soloist_release_x86_64.tar (1).gz", and some unpack it.
func FindDownload(dir string) string {
	name := Archive()
	if name == "" {
		return ""
	}
	stem, _, _ := strings.Cut(name, ".")
	files, _ := os.ReadDir(dir)
	best, at := "", time.Time{}
	for _, f := range files {
		n := strings.ToLower(f.Name())
		if !strings.HasPrefix(n, stem) || strings.HasSuffix(n, ".part") || strings.HasSuffix(n, ".crdownload") || strings.HasSuffix(n, ".download") {
			continue
		}
		p := filepath.Join(dir, f.Name())
		if f.IsDir() {
			p = filepath.Join(p, Exe())
		}
		if i, err := os.Stat(p); err == nil && i.Mode().IsRegular() && i.Size() > 0 && i.ModTime().After(at) {
			best, at = p, i.ModTime()
		} else if err == nil && best == "" && i.Mode().IsRegular() {
			best = p
		}
	}
	return best
}

// maxExe is more than Soloist's program takes.
const maxExe = 512 << 20

// Install takes Soloist's program from Spotify's download, or the program
// itself, to a place, and returns its version. What is there already stays
// unless the new one runs.
func Install(ctx context.Context, from, to string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return "", err
	}
	tmp := filepath.Join(filepath.Dir(to), "new-"+filepath.Base(to))
	defer os.Remove(tmp)
	if err := extract(from, tmp); err != nil {
		return "", err
	}
	v, err := Version(ctx, tmp)
	if err != nil {
		return "", err
	}
	os.Remove(to)
	return v, os.Rename(tmp, to)
}

func extract(from, to string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 4)
	io.ReadFull(f, head)
	f.Seek(0, io.SeekStart)
	switch {
	case head[0] == 0x1f && head[1] == 0x8b:
		gz, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		return untar(gz, to)
	case string(head) == "PK\x03\x04":
		size, err := f.Seek(0, io.SeekEnd)
		if err != nil {
			return err
		}
		z, err := zip.NewReader(f, size)
		if err != nil {
			return err
		}
		for _, m := range z.File {
			if path.Base(m.Name) == Exe() && m.Mode().IsRegular() {
				r, err := m.Open()
				if err != nil {
					return err
				}
				defer r.Close()
				return write(r, to)
			}
		}
		return errNotSoloist
	case filepath.Base(from) == Exe():
		return write(f, to)
	}
	// A browser may have unpacked the gzip, and left the tar.
	return untar(f, to)
}

var errNotSoloist = errors.New("this is not Soloist for this computer")

func untar(r io.Reader, to string) error {
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if err != nil {
			return errNotSoloist
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == Exe() {
			return write(t, to)
		}
	}
}

func write(r io.Reader, to string) error {
	os.Remove(to)
	f, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, maxExe+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > maxExe {
		err = errNotSoloist
	}
	return err
}

var version = regexp.MustCompile(`^soloist (\d[\w.]*)`)

// Version asks a program for Soloist's version.
func Version(ctx context.Context, exe string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "--version")
	hide(cmd)
	out, err := cmd.Output()
	if m := version.FindSubmatch(out); m != nil {
		return string(m[1]), nil
	}
	if err != nil {
		return "", fmt.Errorf("Soloist does not run on this computer: %w", err)
	}
	return "", errNotSoloist
}

// SaveKey has Soloist keep the user's key in its data directory. It goes
// through the program's input: what is on its command line others on this
// computer can read.
func SaveKey(ctx context.Context, exe, data, key string) error {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 4096 || strings.IndexFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) >= 0 {
		return errors.New("this is not a key for Soloist: it has no spaces")
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	os.Chmod(data, 0o700)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "setup-api-key", "--data-dir", data)
	cmd.Stdin = strings.NewReader(key + "\n")
	hide(cmd)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("Soloist did not take the key: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
