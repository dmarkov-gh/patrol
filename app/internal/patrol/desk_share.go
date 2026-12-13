package patrol

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"patrol/internal/bus"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// CommentTask stores the user's note and files for the task and sends them to its planner, now or at its next start.
func (d desk) CommentTask(ctx context.Context, key, text string, images, docs []tracker.Blob) error {
	if !taskKey.MatchString(key) {
		return fmt.Errorf("bad key %q", key)
	}

	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	_, err := d.p.tasks.Note(ctx, key, text, uploads(images, docs)...)

	return err
}

// AnswerTask stores the user's answer to the planner's open question and sends it to the planner, which gets it at once while it waits,
// else at its next start.
func (d desk) AnswerTask(ctx context.Context, key string, id int64, option, text string, images, docs []tracker.Blob) error {
	if !taskKey.MatchString(key) {
		return fmt.Errorf("bad key %q", key)
	}

	if err := tracker.CheckUploads(images, docs); err != nil {
		return err
	}

	return d.p.tasks.Answer(ctx, key, id, option, text, uploads(images, docs)...)
}

// ChatFiles stores a new chat's uploads under shared/tmp, which the task-scratch reclaim sweeps, and returns their paths
// from the repo root, the chat's cwd, images first.
func (d desk) ChatFiles(images, docs []tracker.Blob) ([]string, error) {
	if err := tracker.CheckUploads(images, docs); err != nil {
		return nil, err
	}

	dir := filepath.Join(d.p.paths.Work, "shared", "tmp")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("chat files: %w", err)
	}

	out := make([]string, 0, len(images)+len(docs))

	for _, b := range slices.Concat(images, docs) {
		full := filepath.Join(dir, tracker.StoredName(b.Name))
		if err := os.WriteFile(full, b.Data, 0o600); err != nil {
			return nil, fmt.Errorf("chat files: %w", err)
		}

		rel, err := filepath.Rel(d.p.paths.Root, full)
		if err != nil {
			return nil, fmt.Errorf("chat files: %w", err)
		}

		out = append(out, rel)
	}

	return out, nil
}

// uploads are the blobs as a delivery's uploads, images first.
func uploads(images, docs []tracker.Blob) []bus.Upload {
	out := make([]bus.Upload, 0, len(images)+len(docs))

	for _, b := range images {
		out = append(out, bus.Upload{Kind: bus.UploadImage, Name: b.Name, Data: b.Data})
	}

	for _, b := range docs {
		out = append(out, bus.Upload{Kind: bus.UploadDoc, Name: b.Name, Data: b.Data})
	}

	return out
}

func (d desk) SharedFile(key, name string) (path string, image bool) {
	if !taskKey.MatchString(key) {
		return "", false
	}

	for _, f := range d.p.tasks.Shared(key) {
		if f.Name == name {
			return d.p.tasks.SharedPath(key, name), f.Image
		}
	}

	return "", false
}

func sharedFiles(p *Patrol, key string) []web.SharedFile {
	files := p.tasks.Shared(key)
	out := make([]web.SharedFile, 0, len(files))

	for _, f := range files {
		out = append(out, web.SharedFile{Name: f.Name, Who: web.Sharer(f.Who), At: f.At, Size: f.Size, Image: f.Image})
	}

	return out
}
