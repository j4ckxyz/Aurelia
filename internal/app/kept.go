package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
)

// The settings and the list of downloads are the files whose loss costs
// the user something. Each is written whole beside its place, and on the
// disk before it takes it; a copy follows, which is read when the file
// itself turns out damaged, as a full disk, a crash of the system or a
// sync tool can leave one.

func copyOf(path string) string { return path + ".bak" }

// writeKept writes a file and its copy. What a new version no longer
// holds, as the token of an account signed out of, is in neither.
func writeKept(path string, b []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := replaceFile(path, b, perm, true); err != nil {
		return err
	}
	if err := replaceFile(copyOf(path), b, perm, false); err != nil {
		log.Printf("the copy of %s: %v", filepath.Base(path), err)
	}
	return nil
}

// replaceFile puts a file in the place of another, which stays as it was
// if anything fails. synced waits until the disk has it.
func replaceFile(path string, b []byte, perm os.FileMode, synced bool) error {
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil && synced {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// readKept reads a file of writeKept into v, or its copy when the file is
// damaged or gone. The error is fs.ErrNotExist when there is neither, and
// another when what there is cannot be read: v is then as it was, and a
// damaged file is set aside under a name of its own, for nothing to
// write over it.
func readKept[T any](path string, v *T) error {
	b, err := os.ReadFile(path)
	if err == nil {
		if err = decodeKept(b, v); err == nil {
			return nil
		}
		if rerr := os.Rename(path, path+".damaged"); rerr != nil {
			log.Printf("setting %s aside: %v", filepath.Base(path), rerr)
		}
		err = fmt.Errorf("%s is damaged: %w", filepath.Base(path), err)
	}
	b, cerr := os.ReadFile(copyOf(path))
	if cerr == nil {
		if cerr = decodeKept(b, v); cerr == nil {
			log.Printf("reading the copy of %s: %v", filepath.Base(path), err)
			return nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(cerr, fs.ErrNotExist) {
		err = fmt.Errorf("the copy of %s: %w", filepath.Base(path), cerr)
	}
	return err
}

// decodeKept reads JSON into v, and leaves v alone when it is damaged. A
// value of another kind than expected, as another version may have written,
// is passed over and the rest is read.
func decodeKept[T any](b []byte, v *T) error {
	got := *v
	err := json.Unmarshal(b, &got)
	var kind *json.UnmarshalTypeError
	if err != nil && !errors.As(err, &kind) {
		return err
	}
	*v = got
	return nil
}
