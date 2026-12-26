package tracker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
	"unicode/utf8"

	"patrol/internal/bus"
)

const (
	MaxImage  = 5 << 20
	MaxDoc    = 256 << 10
	MaxImages = 12
	MaxDocs   = 6
)

var (
	ErrImageType  = errors.New("not png or jpeg")
	ErrImageSize  = errors.New("over 5 MB")
	ErrImageCount = errors.New("over 12 images")
	ErrDocType    = errors.New("not utf-8 text")
	ErrDocSize    = errors.New("over 256 KB")
	ErrDocCount   = errors.New("over 6 docs")

	unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// Blob is an uploaded file.
type Blob struct {
	Name string
	Data []byte
}

func CheckImage(data []byte) error {
	switch http.DetectContentType(data) {
	case "image/png", "image/jpeg":
	default:
		return ErrImageType
	}

	if len(data) > MaxImage {
		return ErrImageSize
	}

	return nil
}

func CheckDoc(data []byte) error {
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return ErrDocType
	}

	if len(data) > MaxDoc {
		return ErrDocSize
	}

	return nil
}

// CheckUploads refuses what Attach would.
func CheckUploads(images, docs []Blob) error {
	if len(images) > MaxImages {
		return ErrImageCount
	}

	if len(docs) > MaxDocs {
		return ErrDocCount
	}

	for _, b := range images {
		if err := CheckImage(b.Data); err != nil {
			return fmt.Errorf("%s: %w", b.Name, err)
		}
	}

	for _, b := range docs {
		if err := CheckDoc(b.Data); err != nil {
			return fmt.Errorf("%s: %w", b.Name, err)
		}
	}

	return nil
}

// StoredName is the name an upload is stored under: a timestamp and the upload's name cut to safe characters.
func StoredName(name string) string {
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), unsafeName.ReplaceAllString(filepath.Base(name), "_"))
}

// Owner is what uploads came with: the user's comment or answered ask, neither for the filing.
type Owner struct{ Comment, Ask int64 }

// Attach stores uploads among the item's files: images as shots, the rest as documents.
func (s *Store) Attach(ctx context.Context, work string, id int64, by Owner, images, docs []Blob) error {
	if err := CheckUploads(images, docs); err != nil {
		return err
	}

	dir := filepath.Join(ItemDir(work, id), "files")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("item files: %w", err)
	}

	for kind, list := range map[string][]Blob{ArtShot: images, ArtDoc: docs} {
		for _, b := range list {
			path := filepath.Join(dir, StoredName(b.Name))

			if err := os.WriteFile(path, b.Data, 0o600); err != nil {
				return fmt.Errorf("item files: %w", err)
			}

			if _, err := s.AddArtifact(ctx, &Artifact{Item: id, Comment: by.Comment, Ask: by.Ask, Kind: kind, Path: path,
				Label: b.Name}); err != nil {
				return err
			}
		}
	}

	return nil
}

// Files are the uploads an answer stores on its reply, under the work dir Work.
type Files struct {
	Work string
	Ups  []bus.Upload
}

// attachReply stores the uploads on the reply to the ask and links them as the ask's artifacts.
func (t *txn) attachReply(ctx context.Context, item, askID int64, files []Files) error {
	for _, f := range files {
		if len(f.Ups) == 0 {
			continue
		}

		reply, err := bus.ReplyOf(ctx, t.Tx, askID)
		if err != nil {
			return err
		}

		stored, err := bus.Attach(ctx, t.Tx, f.Work, reply, f.Ups)
		if err != nil {
			return err
		}

		if err := t.link(ctx, item, Owner{Ask: askID}, bus.Dir(f.Work, reply), stored); err != nil {
			return err
		}
	}

	return nil
}

// link records files already stored in dir as the item's artifacts: images as shots, the rest as documents.
func (t *txn) link(ctx context.Context, id int64, by Owner, dir string, files []bus.File) error {
	for _, f := range files {
		kind := ArtDoc
		if f.Kind == bus.UploadImage {
			kind = ArtShot
		}

		if _, err := t.addArtifact(ctx, &Artifact{Item: id, Comment: by.Comment, Ask: by.Ask, Kind: kind,
			Path: filepath.Join(dir, filepath.Base(f.File)), Label: f.Name}); err != nil {
			return err
		}
	}

	return nil
}
