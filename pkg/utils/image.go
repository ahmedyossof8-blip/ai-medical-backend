package utils

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strings"
)

const MaxImageSizeBytes int64 = 10 * 1024 * 1024 // 10MB

var allowedImageMIMEs = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

// ValidatedImage represents an uploaded image that passed size and MIME type validation.
type ValidatedImage struct {
	Filename    string
	ContentType string
	Extension   string
	Data        []byte
}

// ValidateImageFile validates an uploaded multipart image (max 10MB, JPEG/PNG/WEBP via magic bytes).
func ValidateImageFile(fh *multipart.FileHeader) (*ValidatedImage, error) {
	if fh == nil {
		return nil, errors.New("image file is required")
	}
	if fh.Size == 0 {
		return nil, errors.New("uploaded image file is empty")
	}
	if fh.Size > MaxImageSizeBytes {
		return nil, fmt.Errorf("image size %d bytes exceeds maximum allowed size of 10MB", fh.Size)
	}

	file, err := fh.Open()
	if err != nil {
		return nil, fmt.Errorf("failed to open uploaded image: %w", err)
	}
	defer file.Close()

	// Read up to MaxImageSizeBytes + 1 to enforce exact byte limit even if header Size was spoofed.
	limitedReader := io.LimitReader(file, MaxImageSizeBytes+1)
	data, err := io.ReadAll(limitedReader)
	if err != nil {
		return nil, fmt.Errorf("failed to read uploaded image: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("uploaded image file is empty")
	}
	if int64(len(data)) > MaxImageSizeBytes {
		return nil, errors.New("image exceeds maximum allowed size of 10MB")
	}

	detectedMIME := http.DetectContentType(data)
	ext, ok := allowedImageMIMEs[detectedMIME]
	if !ok {
		return nil, fmt.Errorf("unsupported image type %q; allowed types: JPEG, PNG, WEBP", detectedMIME)
	}

	origExt := strings.ToLower(filepath.Ext(fh.Filename))
	if origExt == ".jpeg" && ext == ".jpg" {
		ext = ".jpeg"
	}

	return &ValidatedImage{
		Filename:    fh.Filename,
		ContentType: detectedMIME,
		Extension:   ext,
		Data:        data,
	}, nil
}

