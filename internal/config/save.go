package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"mediaflow/internal/parser"
)

// Save uses a sibling temporary file so notify always sees a complete document.
func (c Config) Save(dir string) (err error) {
	if c.Hybrid {
		_, err = c.Commit(dir)
		return err
	}
	if err = c.Validate(dir); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	target, err := parser.AppFile(filepath.Join(dir, Filename))
	if err != nil {
		return err
	}
	root, err := parser.ReadPath(dir)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(root, "mediaflow-config-*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	_, err = f.Write(append(data, '\n'))
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}
