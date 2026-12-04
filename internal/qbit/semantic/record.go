package semantic

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// The files of a model2vec model directory.
const (
	ConfigFile    = "config.json"
	TokenizerFile = "tokenizer.json"
	WeightsFile   = "model.safetensors"
	// RecordName is the install record, written last and atomically: a
	// directory without it is not an installed model, whatever else is in it.
	RecordName = "model.json"
)

// ErrNotInstalled means the model directory has no install record.
var ErrNotInstalled = errors.New("semantic model not installed")

// RecordFile describes one installed file.
type RecordFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Record is what `qbit-jay semantic install` writes after it has downloaded and
// verified every file: which model, which revision, under which license, and
// the sha256 and size of each file.
type Record struct {
	Name        string       `json:"name"`
	Revision    string       `json:"revision"`
	License     string       `json:"license"`
	Source      string       `json:"source,omitempty"`
	InstalledAt string       `json:"installed_at"`
	Files       []RecordFile `json:"files"`
}

// File returns the entry of the named file.
func (r Record) File(name string) (RecordFile, bool) {
	for _, f := range r.Files {
		if f.Name == name {
			return f, true
		}
	}
	return RecordFile{}, false
}

// ModelID is the identity written to `embedding_model` next to every vector:
// qbit:<name>@<first 12 hex of the weights' sha256>. Vectors of two models are
// never compared, and a value without the "qbit:" prefix is foreign.
func (r Record) ModelID() string {
	w, _ := r.File(WeightsFile)
	prefix := w.SHA256
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	return "qbit:" + r.Name + "@" + prefix
}

// ReadRecord reads dir's install record; ErrNotInstalled when there is none.
func ReadRecord(dir string) (Record, error) {
	raw, err := os.ReadFile(filepath.Join(dir, RecordName))
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, ErrNotInstalled
	}
	if err != nil {
		return Record{}, err
	}
	var rec Record
	if err := json.Unmarshal(raw, &rec); err != nil {
		return Record{}, fmt.Errorf("semantic model record %s: %w", filepath.Join(dir, RecordName), err)
	}
	for _, name := range []string{ConfigFile, TokenizerFile, WeightsFile} {
		if f, ok := rec.File(name); !ok || f.SHA256 == "" {
			return Record{}, fmt.Errorf("semantic model record %s lists no %s", filepath.Join(dir, RecordName), name)
		}
	}
	return rec, nil
}

// WriteRecord writes dir's install record atomically (a temporary file in the
// same directory, then a rename).
func WriteRecord(dir string, rec Record) error {
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, RecordName+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, filepath.Join(dir, RecordName)); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
