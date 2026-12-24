package catalogue

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"

	"herathsuperpos/backend/internal/database"
)

const MaxImageBytes = 2 * 1024 * 1024
const MaxImageEdge = 2048

type ImageStore struct{ Directory string }

var imageName = regexp.MustCompile(`^[a-f0-9]{64}\.png$`)

func (s ImageStore) save(encoded string) (*string, error) {
	if encoded == "" {
		return nil, nil
	}
	invalid := database.InvalidField("product_image")
	if len(encoded) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
		return nil, invalid
	}
	data, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil || len(data) > MaxImageBytes {
		return nil, invalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width < 1 || cfg.Height < 1 ||
		cfg.Width > MaxImageEdge || cfg.Height > MaxImageEdge {
		return nil, invalid
	}
	pixels, _, err := image.Decode(bytes.NewReader(data))
	if err != nil || pixels.Bounds().Dx() != cfg.Width || pixels.Bounds().Dy() != cfg.Height {
		return nil, invalid
	}
	var clean bytes.Buffer
	if err := png.Encode(&clean, pixels); err != nil {
		return nil, err
	}
	hash := sha256.Sum256(clean.Bytes())
	name := hex.EncodeToString(hash[:]) + ".png"
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(s.Directory, name)
	if _, err := os.Stat(path); err == nil {
		return &name, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Publish a complete immutable file before committing the catalogue reference.
	tmp, err := os.CreateTemp(s.Directory, ".upload-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(clean.Bytes())
	syncErr := tmp.Sync()
	if err := errors.Join(writeErr, syncErr, tmp.Close()); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		if _, statErr := os.Stat(path); statErr != nil {
			return nil, err
		}
	}
	return &name, nil
}

func (s ImageStore) open(name string) (*os.File, error) {
	if !imageName.MatchString(name) {
		return nil, database.ErrNotFound
	}
	return os.Open(filepath.Join(s.Directory, name))
}
