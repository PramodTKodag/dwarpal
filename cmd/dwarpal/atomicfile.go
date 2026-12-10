package main

import (
	"os"
	"path/filepath"
)

// pendingFile is a fully written, synced temp file next to path, waiting to replace it.
type pendingFile struct {
	tmp, path string
}

// stageFile writes data with perm to a temp file in path's directory and syncs it. Nothing at
// path changes until commit. Errors name path's base name only.
func stageFile(path string, data []byte, perm os.FileMode) (_ *pendingFile, err error) {
	name := filepath.Base(path)
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+name+".tmp-*")
	if err != nil {
		return nil, fileError("write", name, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err = tmp.Chmod(perm); err != nil {
		return nil, fileError("write", name, err)
	}
	if _, err = tmp.Write(data); err != nil {
		return nil, fileError("write", name, err)
	}
	if err = tmp.Sync(); err != nil {
		return nil, fileError("write", name, err)
	}
	if err = tmp.Close(); err != nil {
		return nil, fileError("write", name, err)
	}
	return &pendingFile{tmp: tmp.Name(), path: path}, nil
}

// commit renames the staged file over path, so a reader sees the old file or the new one.
func (p *pendingFile) commit() error {
	if err := os.Rename(p.tmp, p.path); err != nil {
		return fileError("write", filepath.Base(p.path), err)
	}
	return nil
}

// discard removes the staged file. It is safe on nil and after commit.
func (p *pendingFile) discard() {
	if p != nil {
		_ = os.Remove(p.tmp)
	}
}

// writeFileAtomic replaces path with data (perm) through a synced temp file and a rename.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	pending, err := stageFile(path, data, perm)
	if err != nil {
		return err
	}
	if err := pending.commit(); err != nil {
		pending.discard()
		return err
	}
	return nil
}
